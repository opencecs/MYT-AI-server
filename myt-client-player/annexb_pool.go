package main

import (
	"encoding/binary"
	"sync"
)

// annexb_pool.go — H.264 Annex-B 字节缓冲池。
// 在视频源出口直接把 NALU 列表一次性拼成连续的 0x00000001 Annex-B 块，
// 传给解码线程消费/丢弃后立即归还池中，消除每帧 2~4 次整帧分配，降低多窗口 GC 抖动。

const (
	// annexBMaxFrameSize 单帧上限（与既有 8MB 防护对齐）
	annexBMaxFrameSize = 8 * 1024 * 1024
	// annexBPoolMaxCap 池化回收上限（超 512KB 的极端大帧直接丢弃由 GC 回收，防常驻内存膨胀）
	annexBPoolMaxCap = 512 * 1024
)

var annexBPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 64*1024)
		return &b
	},
}

// packAnnexB 将不带 start code 的 NALU 列表一次性拼装为连续的 Annex-B 字节切片。
// 返回的切片来自 annexBPool，调用方消费或丢弃完毕后必须调用 putAnnexB 归还。
func packAnnexB(nalus [][]byte) []byte {
	totalSize := 0
	for _, n := range nalus {
		if len(n) == 0 {
			continue
		}
		totalSize += 4 + len(n)
	}
	if totalSize == 0 || totalSize > annexBMaxFrameSize {
		return nil
	}

	var buf []byte
	if bp, ok := annexBPool.Get().(*[]byte); ok && bp != nil && cap(*bp) >= totalSize {
		buf = (*bp)[:totalSize]
	} else {
		buf = make([]byte, totalSize)
	}

	off := 0
	for _, n := range nalus {
		if len(n) == 0 {
			continue
		}
		binary.BigEndian.PutUint32(buf[off:], 0x00000001)
		off += 4
		copy(buf[off:], n)
		off += len(n)
	}
	return buf
}

// putAnnexB 将 packAnnexB 产出的缓冲归还池中（nil 或超大帧直接忽略）。
func putAnnexB(buf []byte) {
	if buf == nil || cap(buf) > annexBPoolMaxCap {
		return
	}
	b := buf[:0]
	annexBPool.Put(&b)
}
