package iscsitarget

import (
	"encoding/binary"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"
)

const loginReadTimeout = 30 * time.Second

func (s *Session) handleLogin(target *Target) error {
	stage := byte(StageSecurityNegotiation)
	var isid [6]byte
	defer s.Conn.SetReadDeadline(time.Time{})

	for {
		s.Conn.SetReadDeadline(time.Now().Add(loginReadTimeout))
		pdu, err := ReadPDU(s.Conn, false, false)
		if err != nil {
			return fmt.Errorf("read login: %w", err)
		}

		if pdu.BasicHeader.Opcode() != OpLoginReq {
			return fmt.Errorf("expected login request, got opcode 0x%02x", pdu.BasicHeader.Opcode())
		}

		kv := ParseKeyValue(pdu.Data)

		if iq, ok := kv["InitiatorName"]; ok {
			s.InitiatorIQN = iq
		}

		copy(isid[:], pdu.BasicHeader[8:14])

		if st, ok := kv["SessionType"]; ok && st == "Discovery" {
			s.IsDiscovery = true
		}
		isDiscovery := s.IsDiscovery

		// 非 Discovery 登录校验 TargetName（暂不踢旧 session，等所有参数校验通过准备进 FullFeature 再踢）
		targetName := kv["TargetName"]
		if !isDiscovery && targetName != "" && s.IQN == "" {
			target.mu.RLock()
			entry, found := target.entries[targetName]
			target.mu.RUnlock()
			if !found {
				s.sendLoginReject(pdu, isid, stage)
				return fmt.Errorf("unknown target: %s", targetName)
			}
			s.LUNManager = entry.LUNs
			s.IQN = entry.IQN
		}

		nsg := pdu.BasicHeader.LoginNSG()
		csg := pdu.BasicHeader.LoginCSG()
		isTransit := pdu.BasicHeader[1]&0x80 != 0
		isContinue := pdu.BasicHeader[1]&0x40 != 0

		if csg != stage {
			stage = csg
		}
		if isContinue && !isTransit && nsg > stage {
			isTransit = true
		}

		// 进入 FullFeature 前，非 Discovery 会话必须已绑定有效 TargetName / LUNManager
		if !isDiscovery && isTransit && nsg == byte(StageFullFeature) && (s.LUNManager == nil || s.IQN == "") {
			s.sendLoginReject(pdu, isid, stage)
			return fmt.Errorf("missing TargetName for normal session")
		}

		respKV := map[string]string{}

		// 安全协商阶段处理 AuthMethod
		if stage == byte(StageSecurityNegotiation) {
			if authMethod, ok := kv["AuthMethod"]; ok {
				if strings.Contains(authMethod, "None") {
					respKV["AuthMethod"] = "None"
				} else if strings.Contains(authMethod, "CHAP") {
					s.sendLoginReject(pdu, isid, stage)
					return fmt.Errorf("CHAP authentication not supported")
				} else {
					s.sendLoginReject(pdu, isid, stage)
					return fmt.Errorf("unsupported AuthMethod: %s", authMethod)
				}
			}
		}

		// MaxRecvDataSegmentLength: 声明型参数（RFC 7143 13.12），无条件记录 Initiator 声明值用于 Data-In 分片
		if v, ok := kv["MaxRecvDataSegmentLength"]; ok {
			if n, err := strconv.Atoi(v); err == nil && n >= 512 {
				initiatorMRDSL := uint32(n)
				if initiatorMRDSL > 16777215 {
					initiatorMRDSL = 16777215
				}
				s.InitiatorMaxRecvLen = initiatorMRDSL
			}
		}

		// Operational 参数只在操作协商阶段或直接转入 FullFeature 时回复
		inOpNeg := stage == byte(StageOperationalNegot) || (isTransit && nsg == byte(StageFullFeature))
		if inOpNeg {
			respKV["HeaderDigest"] = "None"
			respKV["DataDigest"] = "None"
			respKV["MaxRecvDataSegmentLength"] = strconv.Itoa(int(s.MaxRecvLen))

			if !isDiscovery {
				// 显式协商 InitialR2T=Yes，避免非请求 Data-Out 与 R2T 逻辑混杂引发流错位
				respKV["InitialR2T"] = "Yes"
				respKV["ImmediateData"] = "Yes"
				respKV["ErrorRecoveryLevel"] = "0"
				respKV["MaxOutstandingR2T"] = strconv.Itoa(DefaultMaxOutstandingR2T)
				respKV["DataPDUInOrder"] = "Yes"
				respKV["DataSequenceInOrder"] = "Yes"
				respKV["DefaultTime2Wait"] = "2"
				respKV["DefaultTime2Retain"] = "0"

				targetMaxBurst := uint32(DefaultMaxBurstLength)
				if v, ok := kv["MaxBurstLength"]; ok {
					if n, err := strconv.Atoi(v); err == nil && n > 0 {
						initiatorMaxBurst := uint32(n)
						if initiatorMaxBurst < targetMaxBurst {
							targetMaxBurst = initiatorMaxBurst
						}
					}
				}
				s.MaxBurstLen = targetMaxBurst
				respKV["MaxBurstLength"] = strconv.Itoa(int(targetMaxBurst))

				targetFirstBurst := uint32(DefaultFirstBurstLength)
				if v, ok := kv["FirstBurstLength"]; ok {
					if n, err := strconv.Atoi(v); err == nil && n > 0 {
						initiatorFirstBurst := uint32(n)
						if initiatorFirstBurst < targetFirstBurst {
							targetFirstBurst = initiatorFirstBurst
						}
					}
				}
				if targetFirstBurst > targetMaxBurst {
					targetFirstBurst = targetMaxBurst
				}
				respKV["FirstBurstLength"] = strconv.Itoa(int(targetFirstBurst))
			}
		}

		respBHS := BHS{}
		respBHS.SetOpcode(OpLoginResp)
		respBHS.SetLoginVersion(VersionMin, VersionMax)
		respBHS.SetITT(pdu.BasicHeader.ITT())
		copy(respBHS[8:14], isid[:])

		// Login 请求不推进 CmdSN（RFC 7143 11.12.6）
		s.ExpCmdSN = pdu.BasicHeader.ScsiCmdSN()
		s.MaxCmdSN = s.ExpCmdSN + 15

		if isTransit {
			origStage := stage
			respBHS.SetLoginStage(stage, nsg)
			respBHS.SetLoginStatus(LoginSuccess)
			respBHS[1] |= 0x80 // T-bit
			stage = nsg

			if nsg == byte(StageFullFeature) {
				s.ID = target.nextSID.Add(1)
				tsih := uint16(s.ID)
				if tsih == 0 {
					tsih = 1
				}
				binary.BigEndian.PutUint16(respBHS[14:16], tsih)

				// 所有认证和参数均已通过：二次校验目标条目未被 DeleteDisk 并发移除，再注册为活跃 session；
				// 如有旧 session 则安全踢除并等待其退出。
				if !isDiscovery && s.IQN != "" {
					target.mu.Lock()
					if _, ok := target.entries[s.IQN]; !ok {
						target.mu.Unlock()
						s.sendLoginReject(pdu, isid, origStage)
						return fmt.Errorf("target removed during login: %s", s.IQN)
					}
					old := target.activeConns[s.IQN]
					target.activeConns[s.IQN] = s
					target.mu.Unlock()
					if old != nil && old != s {
						log.Printf("[iSCSI Target] kicking old session for %s (initiator: %s)", s.IQN, old.InitiatorIQN)
						old.Active.Store(false)
						old.Conn.Close()
						<-old.done
					}
				}
				s.Active.Store(true)
			}
		} else {
			nextStage := csg
			if nsg != 0 {
				nextStage = nsg
			}
			respBHS.SetLoginStage(stage, nextStage)
			respBHS.SetLoginStatus(LoginSuccess)
			stage = nextStage
		}

		respBHS.SetStatSN(s.StatSN)
		s.StatSN++
		respBHS.SetExpCmdSN(s.ExpCmdSN)
		respBHS.SetMaxCmdSN(s.MaxCmdSN)

		respData := BuildKeyValue(respKV)
		respBHS.SetDataSegLen(uint32(len(respData)))

		respPDU := &PDU{BasicHeader: respBHS, Data: respData}
		if err := WritePDU(s.Conn, respPDU, s.HeaderDig, s.DataDig); err != nil {
			return fmt.Errorf("write login response: %w", err)
		}

		if isTransit && nsg == byte(StageFullFeature) {
			return nil
		}
	}
}

// sendLoginReject 发送登录拒绝响应
func (s *Session) sendLoginReject(pdu *PDU, isid [6]byte, stage byte) {
	respBHS := BHS{}
	respBHS.SetOpcode(OpLoginResp)
	respBHS.SetLoginVersion(VersionMin, VersionMax)
	respBHS.SetITT(pdu.BasicHeader.ITT())
	copy(respBHS[8:14], isid[:])
	respBHS.SetLoginStage(stage, stage)
	respBHS.SetLoginStatus(LoginInitiatorErr)
	respBHS[1] |= 0x80 // T-bit

	respData := BuildKeyValue(map[string]string{
		"MaxRecvDataSegmentLength": strconv.Itoa(int(s.MaxRecvLen)),
		"HeaderDigest":             "None",
		"DataDigest":               "None",
	})
	respBHS.SetDataSegLen(uint32(len(respData)))
	WritePDU(s.Conn, &PDU{BasicHeader: respBHS, Data: respData}, s.HeaderDig, s.DataDig)
}
