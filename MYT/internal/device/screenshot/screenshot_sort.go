package screenshot

import (
	"sort"

	"github.com/moyunteng/myt/internal/config"
)

// SortTargets 按设备 + 坑位号排序截图轮询目标，与前端截图模式多选展示顺序对齐：
//   - DeviceIP 为局域网 IP（local/v4，v4 的 DeviceID=主机 IP）：按 IP 数值序
//   - DeviceIP 为 deviceID（public，历史约定）：按 deviceID 字符串序
//
// 形态判定用 IsDeviceID（全仓唯一实现）——按 DeviceIP 字段形态选比较键，
// 与模式语义天然一致（public 设备表条目 IP 恒空、容器 IP 字段装 deviceID），
// 对 v4 的 DeviceID=主机 IP 边界同样自洽（IP 形态走 IP 序）。
// 同设备的坑位相邻（分组排序），决定 worker 任务派发顺序。
func SortTargets(targets []ContainerTarget) {
	cmp := deviceThenSlotComparator()
	sort.SliceStable(targets, func(i, j int) bool {
		return cmp(targets[i], targets[j]) < 0
	})
}

// deviceThenSlotComparator 返回 (设备, 坑位号) 字典序比较器。
func deviceThenSlotComparator() func(a, b ContainerTarget) int {
	return func(a, b ContainerTarget) int {
		var cmp int
		if IsDeviceID(a.DeviceIP) {
			// deviceID 形态（public）：字符串序
			switch {
			case a.DeviceIP < b.DeviceIP:
				cmp = -1
			case a.DeviceIP > b.DeviceIP:
				cmp = 1
			}
		} else {
			// 局域网 IP 形态（local/v4）：IP 数值序
			cmp = config.CompareIP(a.DeviceIP, b.DeviceIP)
		}
		if cmp != 0 {
			return cmp
		}
		return a.IndexNum - b.IndexNum
	}
}
