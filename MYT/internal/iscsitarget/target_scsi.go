package iscsitarget

import (
	"encoding/binary"
	"log"
	"time"
)

func (s *Session) handleSCSICmd(pdu *PDU) {
	cdb := pdu.BasicHeader.ScsiCDB()
	op, lba, xferLen := ParseCDB(cdb)
	lunID := int(pdu.BasicHeader.ScsiLUN() >> 48)

	s.DataSN = 0
	s.advanceCmdSN(pdu)

	if s.LUNManager == nil {
		s.sendSCSIResponse(pdu, StatusCheckCond, SenseNotReady, AscLUNNotReady)
		return
	}

	switch op {
	case OpTestUnitReady:
		if _, ok := s.LUNManager.Get(lunID); !ok {
			s.sendSCSIResponse(pdu, StatusCheckCond, SenseNotReady, AscLUNNotReady)
			return
		}
		s.sendSCSIResponse(pdu, StatusGood, 0, 0)

	case OpInquiry:
		if xferLen == 0 {
			s.sendSCSIResponse(pdu, StatusGood, 0, 0)
			return
		}
		evpd := cdb[1]&0x01 != 0
		pageCode := cdb[2]
		if !evpd {
			if pageCode != 0 {
				s.sendSCSIResponse(pdu, StatusCheckCond, SenseIllReq, AscInvalidField)
				return
			}
			s.sendDataIn(pdu, limitData(BuildInquiry(), xferLen), 0, true)
			return
		}
		vpdData, ok := BuildInquiryVPD(pageCode, s.IQN)
		if !ok {
			s.sendSCSIResponse(pdu, StatusCheckCond, SenseIllReq, AscInvalidField)
			return
		}
		s.sendDataIn(pdu, limitData(vpdData, xferLen), 0, true)

	case OpReadCapacity10:
		lun, ok := s.LUNManager.Get(lunID)
		if !ok {
			s.sendSCSIResponse(pdu, StatusCheckCond, SenseNotReady, AscLUNNotReady)
			return
		}
		s.sendDataIn(pdu, BuildReadCapacity10(lun.Backend.Size(), BlockSize), 0, true)

	case OpServiceActionIn16:
		switch cdb[1] & 0x1f {
		case ServiceActionReadCapacity16:
			lun, ok := s.LUNManager.Get(lunID)
			if !ok {
				s.sendSCSIResponse(pdu, StatusCheckCond, SenseNotReady, AscLUNNotReady)
				return
			}
			if xferLen == 0 {
				s.sendSCSIResponse(pdu, StatusGood, 0, 0)
				return
			}
			s.sendDataIn(pdu, limitData(BuildReadCapacity16(lun.Backend.Size(), BlockSize), xferLen), 0, true)
		default:
			log.Printf("[iSCSI Target] unsupported service action 0x%02x for opcode 0x9e", cdb[1]&0x1f)
			s.sendSCSIResponse(pdu, StatusCheckCond, SenseIllReq, AscInvalidOpCode)
		}

	case OpModeSense6:
		if xferLen == 0 {
			s.sendSCSIResponse(pdu, StatusGood, 0, 0)
			return
		}
		data, ok := BuildModeSense6(cdb[2] & 0x3F)
		if !ok {
			s.sendSCSIResponse(pdu, StatusCheckCond, SenseIllReq, AscInvalidField)
			return
		}
		s.sendDataIn(pdu, limitData(data, xferLen), 0, true)

	case OpModeSense10:
		if xferLen == 0 {
			s.sendSCSIResponse(pdu, StatusGood, 0, 0)
			return
		}
		data, ok := BuildModeSense10(cdb[2] & 0x3F)
		if !ok {
			s.sendSCSIResponse(pdu, StatusCheckCond, SenseIllReq, AscInvalidField)
			return
		}
		s.sendDataIn(pdu, limitData(data, xferLen), 0, true)

	case OpRequestSense:
		s.sendDataIn(pdu, BuildSenseData(SenseNoSense, 0, 0), 0, true)

	case OpReportLUNs:
		if xferLen == 0 {
			s.sendSCSIResponse(pdu, StatusGood, 0, 0)
			return
		}
		luns := s.LUNManager.List()
		ids := make([]int, len(luns))
		for i, l := range luns {
			ids[i] = l.ID
		}
		s.sendDataIn(pdu, limitData(BuildReportLUNs(ids), xferLen), 0, true)

	case OpMaintenanceIn:
		switch cdb[1] & 0x1f {
		case ServiceActionReportSupportedOpcodes:
			if xferLen == 0 {
				s.sendSCSIResponse(pdu, StatusGood, 0, 0)
				return
			}
			reportingOptions := cdb[2] & 0x07
			if reportingOptions == 0 {
				s.sendDataIn(pdu, limitData(BuildSupportedOpcodeList(), xferLen), 0, true)
			} else {
				requestedOp := cdb[3]
				serviceAction := binary.BigEndian.Uint16(cdb[4:6])
				s.sendDataIn(pdu, limitData(BuildSupportedOpcodeOne(requestedOp, serviceAction), xferLen), 0, true)
			}
		default:
			log.Printf("[iSCSI Target] unsupported maintenance service action 0x%02x", cdb[1]&0x1f)
			s.sendSCSIResponse(pdu, StatusCheckCond, SenseIllReq, AscInvalidOpCode)
		}

	case OpRead10, OpRead16:
		lun, ok := s.LUNManager.Get(lunID)
		if !ok {
			s.sendSCSIResponse(pdu, StatusCheckCond, SenseNotReady, AscLUNNotReady)
			return
		}
		lunSize := lun.Backend.Size()
		totalBlocks := uint64(lunSize / BlockSize)
		if lunSize < 0 || lba > totalBlocks || uint64(xferLen) > totalBlocks-lba {
			log.Printf("[iSCSI Target] read beyond LUN size: lba=%d xfer=%d size=%d", lba, xferLen, lunSize)
			s.sendSCSIResponse(pdu, StatusCheckCond, SenseIllReq, AscInvalidField)
			return
		}
		if xferLen == 0 {
			s.sendSCSIResponse(pdu, StatusGood, 0, 0)
			return
		}
		readOff := int64(lba) * BlockSize
		readLen := int64(xferLen) * BlockSize

		// 分批读取+发送，每批不超过 InitiatorMaxRecvLen，避免大磁盘全盘读取时 OOM
		remaining := readLen
		curOff := readOff
		maxBatch := int64(s.InitiatorMaxRecvLen)
		if maxBatch == 0 {
			maxBatch = DefaultMaxRecvDataSegmentLength
		}
		batchBase := uint32(0)
		batchNum := 0
		for remaining > 0 {
			if !s.Active.Load() {
				return
			}
			batchLen := remaining
			if batchLen > maxBatch {
				batchLen = maxBatch
			}
			buf := make([]byte, batchLen)
			if err := lun.Backend.Read(curOff, buf); err != nil {
				log.Printf("[iSCSI Target] read error at %d (batch %d, len=%d): %v", curOff, batchNum, batchLen, err)
				s.sendSCSIResponse(pdu, StatusCheckCond, SenseMediumErr, AscNoAddlSense)
				return
			}
			isFinal := remaining-batchLen <= 0
			s.sendDataIn(pdu, buf, batchBase, isFinal)
			if !s.Active.Load() {
				return
			}
			curOff += batchLen
			batchBase += uint32(batchLen)
			remaining -= batchLen
			batchNum++
		}

	case OpWrite10, OpWrite16:
		lun, ok := s.LUNManager.Get(lunID)
		if !ok {
			s.sendSCSIResponse(pdu, StatusCheckCond, SenseNotReady, AscLUNNotReady)
			return
		}
		lunSize := lun.Backend.Size()
		totalBlocks := uint64(lunSize / BlockSize)
		if lunSize < 0 || lba > totalBlocks || uint64(xferLen) > totalBlocks-lba {
			log.Printf("[iSCSI Target] write beyond LUN size: lba=%d xfer=%d size=%d", lba, xferLen, lunSize)
			s.sendSCSIResponse(pdu, StatusCheckCond, SenseIllReq, AscInvalidField)
			return
		}
		if xferLen == 0 {
			s.sendSCSIResponse(pdu, StatusGood, 0, 0)
			return
		}
		offset := int64(lba) * BlockSize
		size := int64(xferLen) * BlockSize
		if int64(len(pdu.Data)) > size {
			log.Printf("[iSCSI Target] immediate data overflow: got=%d expected<=%d", len(pdu.Data), size)
			s.sendSCSIResponse(pdu, StatusCheckCond, SenseIllReq, AscInvalidField)
			return
		}
		written := int64(0)

		// Handle Immediate Data
		if len(pdu.Data) > 0 {
			if err := lun.Backend.Write(offset, pdu.Data); err != nil {
				log.Printf("[iSCSI Target] write error (immediate) at %d len=%d: %v", offset, len(pdu.Data), err)
				s.sendSCSIResponse(pdu, StatusCheckCond, SenseMediumErr, AscWriteFault)
				return
			}
			written = int64(len(pdu.Data))
		}

		maxBurst := int64(s.MaxBurstLen)
		if maxBurst <= 0 {
			maxBurst = DefaultMaxBurstLength
		}

		// R2T loop: send R2T for remaining data, read Data-Out(s) until fulfilled
		r2tsn := uint32(0)
		for written < size {
			remaining := size - written
			desiredLen := remaining
			if desiredLen > maxBurst {
				desiredLen = maxBurst
			}

			s.nextTTT++
			if s.nextTTT == 0 {
				s.nextTTT = 1 // TTT=0 保留给 unsolicited data
			}
			curTTT := s.nextTTT

			r2tBHS := BHS{}
			r2tBHS.SetOpcode(OpR2T)
			r2tBHS.SetFBit(true) // R2T F-bit 位于 byte1 bit7 (RFC 7143 11.8)
			r2tBHS.SetITT(pdu.BasicHeader.ITT())
			r2tBHS.SetTTT(curTTT)
			r2tBHS.SetLUN(pdu.BasicHeader.ScsiLUN())
			// RFC 7143 11.8.3: R2T 的 StatSN 填当前期望值，禁止递增 StatSN
			r2tBHS.SetStatSN(s.StatSN)
			r2tBHS.SetExpCmdSN(s.ExpCmdSN)
			r2tBHS.SetMaxCmdSN(s.MaxCmdSN)
			binary.BigEndian.PutUint32(r2tBHS[36:], r2tsn)
			binary.BigEndian.PutUint32(r2tBHS[40:], uint32(written))
			binary.BigEndian.PutUint32(r2tBHS[44:], uint32(desiredLen))

			r2tPDU := &PDU{BasicHeader: r2tBHS}
			if err := WritePDU(s.Conn, r2tPDU, s.HeaderDig, s.DataDig); err != nil {
				log.Printf("[iSCSI Target] write R2T: %v", err)
				s.Active.Store(false)
				return
			}

			// Read Data-Out(s) until this R2T is fulfilled
			r2tReceived := int64(0)
			for r2tReceived < desiredLen {
				s.Conn.SetReadDeadline(time.Now().Add(30 * time.Second))
				dataPDU, err := ReadPDU(s.Conn, s.HeaderDig, s.DataDig)
				s.Conn.SetReadDeadline(time.Time{})
				if err != nil {
					log.Printf("[iSCSI Target] read data-out: %v", err)
					s.Active.Store(false)
					return
				}
				switch dataPDU.BasicHeader.Opcode() {
				case OpNopOut:
					s.handleNopOut(dataPDU)
					continue
				case OpScsiDataOut:
					if dataPDU.BasicHeader.ITT() != pdu.BasicHeader.ITT() || dataPDU.BasicHeader.TTT() != curTTT {
						log.Printf("[iSCSI Target] mismatched data-out ITT=0x%x/0x%x TTT=0x%x/0x%x",
							dataPDU.BasicHeader.ITT(), pdu.BasicHeader.ITT(),
							dataPDU.BasicHeader.TTT(), curTTT)
						s.Active.Store(false)
						return
					}
					if len(dataPDU.Data) == 0 {
						log.Printf("[iSCSI Target] empty data-out PDU during R2T (ITT=0x%x TTT=0x%x), aborting",
							dataPDU.BasicHeader.ITT(), curTTT)
						s.sendSCSIResponse(pdu, StatusCheckCond, SenseIllReq, AscInvalidField)
						s.Active.Store(false)
						return
					}
					bufOff := int64(binary.BigEndian.Uint32(dataPDU.BasicHeader[40:44]))
					if bufOff < 0 || bufOff+int64(len(dataPDU.Data)) > size {
						log.Printf("[iSCSI Target] data-out offset out of range: bufOff=%d len=%d size=%d", bufOff, len(dataPDU.Data), size)
						s.sendSCSIResponse(pdu, StatusCheckCond, SenseIllReq, AscInvalidField)
						return
					}
					if err := lun.Backend.Write(offset+bufOff, dataPDU.Data); err != nil {
						log.Printf("[iSCSI Target] write error at %d: %v", offset+bufOff, err)
						s.sendSCSIResponse(pdu, StatusCheckCond, SenseMediumErr, AscWriteFault)
						return
					}
					written += int64(len(dataPDU.Data))
					r2tReceived += int64(len(dataPDU.Data))
				default:
					// 等待 Data-Out 期间到达的流水线 PDU 暂存待后续处理，不直接丢弃
					if len(s.pendingPDUs) < 64 {
						s.pendingPDUs = append(s.pendingPDUs, dataPDU)
						continue
					}
					log.Printf("[iSCSI Target] too many pipelined PDUs during R2T, closing session")
					s.Active.Store(false)
					return
				}
			}
			r2tsn++
		}
		// FUA（Force Unit Access，CDB byte1 bit3）：写必须落盘后才算完成
		if cdb[1]&0x08 != 0 {
			if err := lun.Backend.Sync(); err != nil {
				log.Printf("[iSCSI Target] FUA sync error (LUN %d): %v", lunID, err)
				s.sendSCSIResponse(pdu, StatusCheckCond, SenseMediumErr, AscWriteFault)
				return
			}
		}
		s.sendSCSIResponse(pdu, StatusGood, 0, 0)

	case OpWriteSame10, OpWriteSame16, OpUnmap:
		s.sendSCSIResponse(pdu, StatusCheckCond, SenseIllReq, AscInvalidOpCode)

	case OpSyncCache10, OpSyncCache16:
		lun, ok := s.LUNManager.Get(lunID)
		if !ok {
			s.sendSCSIResponse(pdu, StatusCheckCond, SenseNotReady, AscLUNNotReady)
			return
		}
		if err := lun.Backend.Sync(); err != nil {
			log.Printf("[iSCSI Target] sync cache error (LUN %d): %v", lunID, err)
			s.sendSCSIResponse(pdu, StatusCheckCond, SenseMediumErr, AscWriteFault)
			return
		}
		s.sendSCSIResponse(pdu, StatusGood, 0, 0)

	case OpStartStopUnit, OpPreventAllow, OpVerify10, OpVerify16, OpPrefetch10, OpPrefetch16:
		s.sendSCSIResponse(pdu, StatusGood, 0, 0)

	default:
		log.Printf("[iSCSI Target] unsupported SCSI opcode 0x%02x from LUN %d", op, lunID)
		s.sendSCSIResponse(pdu, StatusCheckCond, SenseIllReq, AscInvalidOpCode)
	}
}

func limitData(data []byte, xferLen uint32) []byte {
	if int(xferLen) < len(data) {
		return data[:int(xferLen)]
	}
	return data
}

func (s *Session) sendDataIn(reqPDU *PDU, data []byte, baseOffset uint32, final bool) {
	totalLen := uint32(len(data))
	if totalLen == 0 {
		if final {
			s.sendSCSIResponse(reqPDU, StatusGood, 0, 0)
		}
		return
	}
	offset := uint32(0)
	maxChunk := s.InitiatorMaxRecvLen
	if maxChunk == 0 {
		maxChunk = DefaultMaxRecvDataSegmentLength
	}

	for offset < totalLen {
		chunkSize := totalLen - offset
		if chunkSize > maxChunk {
			chunkSize = maxChunk
		}
		isFinal := final && (offset+chunkSize >= totalLen)

		respBHS := BHS{}
		respBHS.SetOpcode(OpScsiDataIn)
		if isFinal {
			respBHS.SetFBit(true)
			respBHS[1] |= 0x01 // S-bit (status)
		}
		respBHS.SetITT(reqPDU.BasicHeader.ITT())
		respBHS.SetTTT(0xffffffff)
		respBHS.SetScsiStatus(StatusGood)
		respBHS.SetLUN(reqPDU.BasicHeader.ScsiLUN())
		binary.BigEndian.PutUint32(respBHS[36:], s.DataSN)
		s.DataSN++
		binary.BigEndian.PutUint32(respBHS[40:], baseOffset+offset) // BufferOffset = 批次基址 + 批内偏移
		if isFinal {
			respBHS.SetStatSN(s.StatSN)
			s.StatSN++
		} else {
			respBHS.SetStatSN(s.StatSN)
		}
		respBHS.SetExpCmdSN(s.ExpCmdSN)
		respBHS.SetMaxCmdSN(s.MaxCmdSN)

		chunk := data[offset : offset+chunkSize]
		if err := WritePDU(s.Conn, &PDU{BasicHeader: respBHS, Data: chunk}, s.HeaderDig, s.DataDig); err != nil {
			log.Printf("[iSCSI Target] write data-in: %v", err)
			s.Active.Store(false)
			return
		}
		offset += chunkSize
	}
}

func (s *Session) sendSCSIResponse(reqPDU *PDU, status, senseKey, asc byte) {
	respBHS := BHS{}
	respBHS.SetOpcode(OpScsiResp)
	respBHS.SetFBit(true)
	respBHS.SetITT(reqPDU.BasicHeader.ITT())
	respBHS.SetTTT(0xffffffff)
	respBHS.SetScsiResponse(0)
	respBHS.SetScsiStatus(status)
	respBHS.SetStatSN(s.StatSN)
	s.StatSN++
	respBHS.SetExpCmdSN(s.ExpCmdSN)
	respBHS.SetMaxCmdSN(s.MaxCmdSN)

	if status != StatusGood && senseKey > 0 {
		senseData := BuildSenseData(senseKey, asc, 0)
		// RFC 7143 11.4.7: SCSI Response Data Segment = [uint16 SenseLength][SenseData]
		payload := make([]byte, 2+len(senseData))
		binary.BigEndian.PutUint16(payload[:2], uint16(len(senseData)))
		copy(payload[2:], senseData)
		respBHS.SetDataSegLen(uint32(len(payload)))
		WritePDU(s.Conn, &PDU{BasicHeader: respBHS, Data: payload}, s.HeaderDig, s.DataDig)
		return
	}

	WritePDU(s.Conn, &PDU{BasicHeader: respBHS}, s.HeaderDig, s.DataDig)
}
