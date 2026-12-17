package iscsitarget

import (
	"fmt"
	"log"
	"net"
	"strings"
	"time"
)

func (s *Session) advanceCmdSN(pdu *PDU) {
	if !pdu.BasicHeader.IBit() {
		s.ExpCmdSN = pdu.BasicHeader.ScsiCmdSN() + 1
		s.MaxCmdSN = s.ExpCmdSN + 15
	}
}

func (s *Session) nextPDU(timeout time.Duration) (*PDU, error) {
	if len(s.pendingPDUs) > 0 {
		pdu := s.pendingPDUs[0]
		s.pendingPDUs = s.pendingPDUs[1:]
		return pdu, nil
	}
	if timeout > 0 {
		s.Conn.SetReadDeadline(time.Now().Add(timeout))
		defer s.Conn.SetReadDeadline(time.Time{})
	}
	return ReadPDU(s.Conn, s.HeaderDig, s.DataDig)
}

func (s *Session) handleFullFeature(target *Target) {
	for s.Active.Load() {
		pdu, err := s.nextPDU(idleTimeout)
		if err != nil {
			if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
				// idle 超时：发 NOP-In ping 探测，不直接断开
				if !s.sendNOPInPing() {
					log.Printf("[iSCSI Target] session idle timeout, NOP-In ping failed from %s", s.Conn.RemoteAddr())
					return
				}
				continue
			}
			log.Printf("[iSCSI Target] read PDU error: %v", err)
			return
		}

		switch pdu.BasicHeader.Opcode() {
		case OpScsiCmd:
			s.handleSCSICmd(pdu)
		case OpScsiTaskMgt:
			s.handleScsiTaskManagement(pdu)
		case OpNopOut:
			s.handleNopOut(pdu)
		case OpLogoutReq:
			s.handleLogout(pdu)
			return
		case OpTextReq:
			s.handleText(pdu, target)
		default:
			log.Printf("[iSCSI Target] unhandled opcode 0x%02x", pdu.BasicHeader.Opcode())
		}
	}
}

// sendNOPInPing 发送 unsolicited NOP-In 作为 keepalive 探测
// RFC 7143 11.19.2: unsolicited NOP-In (ITT=0xffffffff) 禁止递增 StatSN
func (s *Session) sendNOPInPing() bool {
	respBHS := BHS{}
	respBHS.SetOpcode(OpNopIn)
	respBHS.SetFBit(true)
	respBHS.SetITT(0xffffffff)
	respBHS.SetTTT(0xffffffff)
	respBHS.SetStatSN(s.StatSN)
	respBHS.SetExpCmdSN(s.ExpCmdSN)
	respBHS.SetMaxCmdSN(s.MaxCmdSN)

	if err := WritePDU(s.Conn, &PDU{BasicHeader: respBHS}, s.HeaderDig, s.DataDig); err != nil {
		log.Printf("[iSCSI Target] write NOP-In ping: %v", err)
		return false
	}
	return true
}

func (s *Session) handleNopOut(pdu *PDU) {
	s.advanceCmdSN(pdu)
	// RFC 7143 11.18: ITT==0xffffffff 表示无须响应的 ping 确认，禁止回复 NOP-In
	if pdu.BasicHeader.ITT() == 0xffffffff {
		return
	}
	respBHS := BHS{}
	respBHS.SetOpcode(OpNopIn)
	respBHS.SetFBit(true)
	respBHS.SetITT(pdu.BasicHeader.ITT())
	respBHS.SetTTT(0xffffffff)
	respBHS.SetStatSN(s.StatSN)
	s.StatSN++
	respBHS.SetExpCmdSN(s.ExpCmdSN)
	respBHS.SetMaxCmdSN(s.MaxCmdSN)
	if err := WritePDU(s.Conn, &PDU{BasicHeader: respBHS, Data: pdu.Data}, s.HeaderDig, s.DataDig); err != nil {
		log.Printf("[iSCSI Target] write nop-in: %v", err)
		s.Active.Store(false)
	}
}

func (s *Session) handleLogout(pdu *PDU) {
	s.advanceCmdSN(pdu)
	respBHS := BHS{}
	respBHS.SetOpcode(OpLogoutResp)
	respBHS.SetFBit(true)
	respBHS.SetITT(pdu.BasicHeader.ITT())
	respBHS.SetScsiResponse(0) // Response = 0 (connection or session closed successfully)
	respBHS.SetStatSN(s.StatSN)
	s.StatSN++
	respBHS.SetExpCmdSN(s.ExpCmdSN)
	respBHS.SetMaxCmdSN(s.MaxCmdSN)
	WritePDU(s.Conn, &PDU{BasicHeader: respBHS}, s.HeaderDig, s.DataDig)
	s.Active.Store(false)
	log.Printf("[iSCSI Target] session logout from %s", s.Conn.RemoteAddr())
}

func (s *Session) handleText(pdu *PDU, target *Target) {
	s.advanceCmdSN(pdu)
	respBHS := BHS{}
	respBHS.SetOpcode(OpTextResp)
	respBHS.SetFBit(true)
	respBHS.SetITT(pdu.BasicHeader.ITT())
	respBHS.SetTTT(0xffffffff)
	respBHS.SetStatSN(s.StatSN)
	s.StatSN++
	respBHS.SetExpCmdSN(s.ExpCmdSN)
	respBHS.SetMaxCmdSN(s.MaxCmdSN)

	var respData []byte
	if len(pdu.Data) > 0 {
		kv := ParseKeyValue(pdu.Data)
		if st, ok := kv["SendTargets"]; ok && st == "All" {
			respData = target.buildSendTargetsResponse(s)
		}
	}

	respBHS.SetDataSegLen(uint32(len(respData)))
	WritePDU(s.Conn, &PDU{BasicHeader: respBHS, Data: respData}, s.HeaderDig, s.DataDig)
}

// buildSendTargetsResponse 构建 SendTargets 响应（所有 IQN + 对应地址）
func (t *Target) buildSendTargetsResponse(s *Session) []byte {
	var addrStr string
	if addr, ok := s.Conn.LocalAddr().(*net.TCPAddr); ok {
		_, p, splitErr := net.SplitHostPort(t.Portal)
		if splitErr != nil || p == "" {
			p = "3260"
		}
		addrStr = fmt.Sprintf("%s,1", net.JoinHostPort(addr.IP.String(), p))
	}

	t.mu.RLock()
	entries := make([]*TargetEntry, len(t.entryList))
	copy(entries, t.entryList)
	t.mu.RUnlock()

	var buf strings.Builder
	for _, e := range entries {
		buf.WriteString("TargetName=")
		buf.WriteString(e.IQN)
		buf.WriteByte(0x00)
		if addrStr != "" {
			buf.WriteString("TargetAddress=")
			buf.WriteString(addrStr)
			buf.WriteByte(0x00)
		}
	}
	return []byte(buf.String())
}

func (s *Session) handleScsiTaskManagement(pdu *PDU) {
	s.advanceCmdSN(pdu)
	respBHS := BHS{}
	respBHS.SetOpcode(OpScsiTaskMgtResp)
	respBHS.SetFBit(true)
	respBHS.SetITT(pdu.BasicHeader.ITT())
	respBHS.SetScsiResponse(0x00) // Function complete (byte 2)
	respBHS.SetStatSN(s.StatSN)
	s.StatSN++
	respBHS.SetExpCmdSN(s.ExpCmdSN)
	respBHS.SetMaxCmdSN(s.MaxCmdSN)
	if err := WritePDU(s.Conn, &PDU{BasicHeader: respBHS}, s.HeaderDig, s.DataDig); err != nil {
		log.Printf("[iSCSI Target] write task management response: %v", err)
	}
}
