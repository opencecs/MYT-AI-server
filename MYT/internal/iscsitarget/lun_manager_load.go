package iscsitarget

import (
	"bytes"
	"encoding/binary"
	"log"
	"os"
	"path/filepath"
)

// LoadExisting 扫描存储目录，加载已有的 .img 文件（保留注册表中的 LUN ID 与类型）
func (m *Manager) LoadExisting() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	regEntries, err := m.loadRegistry()
	if err != nil {
		log.Printf("[iSCSI Target] 加载注册表失败: %v", err)
	}

	usedIDs := make(map[int]bool)

	// 从注册表加载已知路径的磁盘
	for name, storageDir := range m.paths {
		if _, exists := m.byName[name]; exists {
			continue
		}
		dd, err := m.diskDir(storageDir)
		if err != nil {
			log.Printf("[iSCSI Target] 磁盘 %s 存储路径无效: %v", name, err)
			continue
		}
		path := filepath.Join(dd, name+".img")
		if _, err := os.Stat(path); os.IsNotExist(err) {
			continue
		}
		regEntry, hasEntry := regEntries[name]
		backend, thin, err := openBackend(path, regEntry.Type)
		if err != nil {
			log.Printf("[iSCSI Target] 加载磁盘 %s 失败: %v", name, err)
			continue
		}

		lunID := -1
		if hasEntry && regEntry.LUNID >= 0 {
			lunID = regEntry.LUNID
		} else {
			lunID = m.nextLUNIDUnlocked()
		}
		for usedIDs[lunID] {
			lunID = m.nextLUNIDUnlocked()
		}

		lun := &LUN{ID: lunID, Name: name, Thin: thin, Backend: backend, FilePath: path}
		m.luns[lunID] = lun
		m.byName[name] = lun
		usedIDs[lunID] = true
	}

	// 扫描默认目录中可能遗漏的磁盘
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		return err
	}

	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".img" {
			continue
		}
		name := entry.Name()[:len(entry.Name())-4]
		if _, exists := m.byName[name]; exists {
			continue
		}

		path := filepath.Join(m.dir, entry.Name())
		hintType := ""
		if regEntry, ok := regEntries[name]; ok {
			hintType = regEntry.Type
		}
		backend, thin, err := openBackend(path, hintType)
		if err != nil {
			continue
		}
		log.Printf("[iSCSI Target] 发现注册表外的孤儿映像文件，重新注册: %s", path)

		lunID := m.nextLUNIDUnlocked()
		for usedIDs[lunID] {
			lunID = m.nextLUNIDUnlocked()
		}

		lun := &LUN{ID: lunID, Name: name, Thin: thin, Backend: backend, FilePath: path}
		m.luns[lunID] = lun
		m.byName[name] = lun
		m.paths[name] = ""
		usedIDs[lunID] = true
	}

	if err := m.saveRegistry(); err != nil {
		log.Printf("[iSCSI Target] 保存注册表失败: %v", err)
	}

	return nil
}

// openBackend 根据 Magic 头、注册表类型或兼容启发式打开磁盘映像后端
func openBackend(path, hintType string) (Backend, bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, false, err
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	var header [8]byte
	n, _ := f.Read(header[:])
	f.Close()

	// 1. 带 v2 Magic 头的 thin 磁盘（绝对权威）
	if n == 8 && bytes.Equal(header[:], []byte(thinMagic)) {
		tb, err := OpenThinBackend(path)
		if err != nil {
			return nil, false, err
		}
		return tb, true, nil
	}

	// 2. 注册表明确记录了磁盘类型（兼容历史 v1）
	if hintType == "thin" {
		tb, err := OpenThinBackend(path)
		if err != nil {
			return nil, false, err
		}
		return tb, true, nil
	}
	if hintType == "fixed" {
		b, err := OpenFixedBackend(path)
		if err != nil {
			return nil, false, err
		}
		return b, false, nil
	}

	// 3. 旧版无 type 的注册表或孤儿文件兜底判定：
	//    虚拟容量必须是整 GB 且 <= 64TB，且物理大小符合 v1 empty(8B) / full(meta+virt) / partial
	if n == 8 {
		virtSize := int64(binary.LittleEndian.Uint64(header[:]))
		const maxVirt = int64(64) << 40
		if virtSize > 0 && virtSize%(1<<30) == 0 && virtSize <= maxVirt {
			expectedMeta := 8 + (virtSize+thinBlockSize-1)/thinBlockSize + 1
			expectedMeta = (expectedMeta + 4095) & ^4095
			if info.Size() == 8 || info.Size() == expectedMeta+virtSize || (info.Size() >= expectedMeta && info.Size() < virtSize) {
				if tb, err := OpenThinBackend(path); err == nil {
					return tb, true, nil
				}
			}
		}
	}

	b, err := OpenFixedBackend(path)
	if err != nil {
		return nil, false, err
	}
	return b, false, nil
}

func (m *Manager) nextLUNIDUnlocked() int {
	maxID := -1
	for id := range m.luns {
		if id > maxID {
			maxID = id
		}
	}
	return maxID + 1
}
