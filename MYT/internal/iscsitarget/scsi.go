package iscsitarget

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
)

// SCSI Opcode
const (
	OpTestUnitReady     = 0x00
	OpRequestSense      = 0x03
	OpInquiry           = 0x12
	OpModeSense6        = 0x1A
	OpStartStopUnit     = 0x1B
	OpPreventAllow      = 0x1E
	OpReadCapacity10    = 0x25
	OpVerify10          = 0x2F
	OpPrefetch10        = 0x34
	OpRead10            = 0x28
	OpWrite10           = 0x2A
	OpSyncCache10       = 0x35
	OpWriteSame10       = 0x41
	OpUnmap             = 0x42
	OpModeSense10       = 0x5A
	OpAtaPassThrough16  = 0x85
	OpRead16            = 0x88
	OpWrite16           = 0x8A
	OpVerify16          = 0x8F
	OpPrefetch16        = 0x90
	OpSyncCache16       = 0x91
	OpWriteSame16       = 0x93
	OpServiceActionIn16 = 0x9E
	OpReportLUNs        = 0xA0
	OpMaintenanceIn     = 0xA3
)

const (
	ServiceActionReadCapacity16         = 0x10
	ServiceActionReportSupportedOpcodes = 0x0C
)

// SCSI Status
const (
	StatusGood        = 0x00
	StatusCheckCond   = 0x02
	StatusBusy        = 0x08
	StatusTaskSetFull = 0x28
)

// Sense Key
const (
	SenseNoSense   = 0x00
	SenseNotReady  = 0x02
	SenseMediumErr = 0x03
	SenseHardwErr  = 0x04
	SenseIllReq    = 0x05
	SenseUnitAttn  = 0x06
	SenseDataProt  = 0x07
	SenseAborted   = 0x0B
)

const (
	AscNoAddlSense   = 0x00
	AscLUNNotReady   = 0x04
	AscWriteFault    = 0x03
	AscInvalidOpCode = 0x20
	AscInvalidField  = 0x24
)

// BuildSenseData 构造 SCSI Sense 数据（错误上报）。
func BuildSenseData(senseKey, asc, ascq byte) []byte {
	buf := make([]byte, 18)
	buf[0] = 0x70
	buf[2] = senseKey
	buf[7] = 10
	buf[12] = asc
	buf[13] = ascq
	return buf
}

// BuildInquiry 构造标准 INQUIRY 应答（设备标识）。
func BuildInquiry() []byte {
	buf := make([]byte, 96)
	buf[0] = 0x00
	buf[1] = 0x00
	buf[2] = 0x05
	buf[3] = 0x02
	buf[4] = 91
	copy(buf[8:], "MYT     ")
	copy(buf[16:], "iSCSI Disk       ")
	copy(buf[32:], "1.0 ")
	binary.BigEndian.PutUint16(buf[58:], 0x0380)
	binary.BigEndian.PutUint16(buf[60:], 0x0300)
	return buf
}

func unitSerialFromIQN(iqn string) string {
	sum := sha256.Sum256([]byte(iqn))
	return "MYT-" + hex.EncodeToString(sum[:8])
}

// BuildInquiryVPD 构造 INQUIRY EVPD 页应答（0x00 / 0x80 / 0x83 / 0xB0）。
func BuildInquiryVPD(pageCode byte, iqn string) ([]byte, bool) {
	switch pageCode {
	case 0x00:
		pages := []byte{0x00, 0x80, 0x83, 0xB0}
		buf := make([]byte, 4+len(pages))
		buf[0] = 0x00
		buf[1] = 0x00
		binary.BigEndian.PutUint16(buf[2:4], uint16(len(pages)))
		copy(buf[4:], pages)
		return buf, true

	case 0x80:
		serial := unitSerialFromIQN(iqn)
		buf := make([]byte, 4+len(serial))
		buf[0] = 0x00
		buf[1] = 0x80
		binary.BigEndian.PutUint16(buf[2:4], uint16(len(serial)))
		copy(buf[4:], serial)
		return buf, true

	case 0x83:
		serial := unitSerialFromIQN(iqn)
		t10ID := "MYT     " + serial
		desc1 := make([]byte, 4+len(t10ID))
		desc1[0] = 0x02 // Code set: ASCII
		desc1[1] = 0x01 // T10 Vendor ID based
		desc1[3] = byte(len(t10ID))
		copy(desc1[4:], t10ID)

		var descs []byte
		descs = append(descs, desc1...)
		if iqn != "" {
			paddedLen := (len(iqn) + 1 + 3) & ^3 // 含 NUL 结尾按 4 字节对齐（SPC-4 SCSI name string）
			desc2 := make([]byte, 4+paddedLen)
			desc2[0] = 0x03 // Code set: UTF-8
			desc2[1] = 0x08 // SCSI name string
			desc2[3] = byte(paddedLen)
			copy(desc2[4:], iqn)
			descs = append(descs, desc2...)
		}
		buf := make([]byte, 4+len(descs))
		buf[0] = 0x00
		buf[1] = 0x83
		binary.BigEndian.PutUint16(buf[2:4], uint16(len(descs)))
		copy(buf[4:], descs)
		return buf, true

	case 0xB0:
		// Block Limits VPD page (64 bytes total, page length = 60)
		buf := make([]byte, 64)
		buf[0] = 0x00
		buf[1] = 0xB0
		binary.BigEndian.PutUint16(buf[2:4], 60)
		binary.BigEndian.PutUint16(buf[6:8], 8)     // Optimal Transfer Length Granularity: 4KB
		binary.BigEndian.PutUint32(buf[8:12], 512)  // Maximum Transfer Length: 256KB
		binary.BigEndian.PutUint32(buf[12:16], 256) // Optimal Transfer Length: 128KB
		binary.BigEndian.PutUint32(buf[16:20], 512) // Maximum Prefetch Transfer Length: 256KB
		return buf, true

	default:
		return nil, false
	}
}

// BuildReadCapacity10 构造 READ CAPACITY(10) 应答。
func BuildReadCapacity10(size int64, blockSize int) []byte {
	buf := make([]byte, 8)
	blocks := size / int64(blockSize)
	if blocks <= 0 {
		binary.BigEndian.PutUint32(buf[0:], 0)
		binary.BigEndian.PutUint32(buf[4:], uint32(blockSize))
		return buf
	}
	lba64 := blocks - 1
	lba := uint32(lba64)
	if lba64 > 0xFFFFFFFF {
		lba = 0xFFFFFFFF
	}
	binary.BigEndian.PutUint32(buf[0:], lba)
	binary.BigEndian.PutUint32(buf[4:], uint32(blockSize))
	return buf
}

// BuildReadCapacity16 构造 READ CAPACITY(16) 应答。
func BuildReadCapacity16(size int64, blockSize int) []byte {
	buf := make([]byte, 32)
	blocks := size / int64(blockSize)
	var lba uint64
	if blocks > 0 {
		lba = uint64(blocks - 1)
	}
	binary.BigEndian.PutUint64(buf[0:], lba)
	binary.BigEndian.PutUint32(buf[8:], uint32(blockSize))
	return buf
}

func buildCachingModePage() []byte {
	page := make([]byte, 20)
	page[0] = 0x08 // Page Code 0x08: Caching
	page[1] = 18   // Page Length
	page[2] = 0x04 // WCE=1 (Write Cache Enable), RCD=0
	return page
}

// BuildModeSense6 构造 MODE SENSE(6) 应答（含 Caching Page WCE=1，确保内核下发 SYNCHRONIZE CACHE）。
func BuildModeSense6(pageCode byte) ([]byte, bool) {
	switch pageCode {
	case 0x00:
		buf := make([]byte, 4)
		buf[0] = 3
		return buf, true
	case 0x08, 0x3F:
		page := buildCachingModePage()
		buf := make([]byte, 4+len(page))
		buf[0] = byte(len(buf) - 1)
		copy(buf[4:], page)
		return buf, true
	default:
		return nil, false
	}
}

// BuildModeSense10 构造 MODE SENSE(10) 应答。
func BuildModeSense10(pageCode byte) ([]byte, bool) {
	switch pageCode {
	case 0x00:
		buf := make([]byte, 8)
		binary.BigEndian.PutUint16(buf[0:2], 6)
		return buf, true
	case 0x08, 0x3F:
		page := buildCachingModePage()
		buf := make([]byte, 8+len(page))
		binary.BigEndian.PutUint16(buf[0:2], uint16(len(buf)-2))
		copy(buf[8:], page)
		return buf, true
	default:
		return nil, false
	}
}

// BuildReportLUNs 构造 REPORT LUNS 应答。
func BuildReportLUNs(lunIDs []int) []byte {
	buf := make([]byte, 8+len(lunIDs)*8)
	binary.BigEndian.PutUint32(buf[0:], uint32(len(lunIDs)*8))
	for i, id := range lunIDs {
		off := 8 + i*8
		if id < 256 {
			buf[off] = 0x00
			buf[off+1] = byte(id)
		}
	}
	return buf
}

type supportedOpcodeEntry struct {
	op            byte
	serviceAction uint16
	cdbLen        uint16
}

var supportedOpcodes = []supportedOpcodeEntry{
	{OpTestUnitReady, 0, 6},
	{OpRequestSense, 0, 6},
	{OpInquiry, 0, 6},
	{OpModeSense6, 0, 6},
	{OpStartStopUnit, 0, 6},
	{OpPreventAllow, 0, 6},
	{OpReadCapacity10, 0, 10},
	{OpRead10, 0, 10},
	{OpWrite10, 0, 10},
	{OpVerify10, 0, 10},
	{OpPrefetch10, 0, 10},
	{OpSyncCache10, 0, 10},
	{OpModeSense10, 0, 10},
	{OpRead16, 0, 16},
	{OpWrite16, 0, 16},
	{OpVerify16, 0, 16},
	{OpPrefetch16, 0, 16},
	{OpSyncCache16, 0, 16},
	{OpReportLUNs, 0, 12},
	{OpServiceActionIn16, ServiceActionReadCapacity16, 16},
	{OpMaintenanceIn, ServiceActionReportSupportedOpcodes, 12},
}

// BuildSupportedOpcodeOne 构造单命令 SUPPORTED OPCODES 应答。
func BuildSupportedOpcodeOne(op byte, serviceAction uint16) []byte {
	for _, entry := range supportedOpcodes {
		if entry.op == op && (entry.serviceAction == 0 || entry.serviceAction == serviceAction) {
			buf := make([]byte, 4+int(entry.cdbLen))
			buf[1] = 0x03 // supported (0b011)
			binary.BigEndian.PutUint16(buf[2:4], entry.cdbLen)
			return buf
		}
	}
	buf := make([]byte, 4)
	buf[1] = 0x01 // not supported (0b001)
	return buf
}

// BuildSupportedOpcodeList 构造完整 SUPPORTED OPCODES 应答。
func BuildSupportedOpcodeList() []byte {
	buf := make([]byte, 4+len(supportedOpcodes)*8)
	binary.BigEndian.PutUint32(buf[0:], uint32(len(supportedOpcodes)*8))
	for i, item := range supportedOpcodes {
		off := 4 + i*8
		buf[off] = item.op
		if item.serviceAction != 0 {
			binary.BigEndian.PutUint16(buf[off+2:], item.serviceAction)
			buf[off+5] = 0x01 // service action valid
		}
		binary.BigEndian.PutUint16(buf[off+6:], item.cdbLen)
	}
	return buf
}

// ParseCDB 解析 SCSI 命令描述块（操作码/LBA/传输长度）。
func ParseCDB(cdb []byte) (op byte, lba uint64, xferLen uint32) {
	if len(cdb) < 16 {
		return
	}
	op = cdb[0]
	switch op {
	case OpRead10, OpWrite10, OpWriteSame10:
		lba = uint64(binary.BigEndian.Uint32(cdb[2:6]))
		xferLen = uint32(binary.BigEndian.Uint16(cdb[7:9]))
	case OpRead16, OpWrite16, OpWriteSame16:
		lba = binary.BigEndian.Uint64(cdb[2:10])
		xferLen = binary.BigEndian.Uint32(cdb[10:14])
	case OpServiceActionIn16:
		xferLen = binary.BigEndian.Uint32(cdb[10:14])
	case OpMaintenanceIn:
		xferLen = binary.BigEndian.Uint32(cdb[6:10])
	case OpInquiry:
		xferLen = uint32(binary.BigEndian.Uint16(cdb[3:5]))
	case OpModeSense6:
		xferLen = uint32(cdb[4])
	case OpModeSense10:
		xferLen = uint32(binary.BigEndian.Uint16(cdb[7:9]))
	case OpReportLUNs:
		xferLen = binary.BigEndian.Uint32(cdb[6:10])
	}
	return
}
