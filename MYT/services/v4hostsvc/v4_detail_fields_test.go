package v4hostsvc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestCacheItemFromInstanceDetailFields — V4 实例详情字段透传（「容器详情」弹窗数据源）：
// host_ports（adb/grpc/cast/audio/control）、adb_port、pid、disk_used_mb、三件套路径
// 必须从 REST 列表条目完整落到 config.AndroidInfo（v4host → v4CacheItem → config 链路）。
// 序号经共享 indexer 派生（此处单独实例，单实例恒 1）。
func TestCacheItemFromInstanceDetailFields(t *testing.T) {
	body := `{"code":0,"message":"ok","data":{"total":1,"instances":[
		{"backend":"default","id":"android-1793244149-690","name":"obric","variant":"obric","state":"running","running":true,"pid":20,
		 "adb_port":15362,"cast_port":12000,"control_port":0,
		 "host_ports":{"adb":30000,"grpc":30001,"cast":30002,"audio":30003,"control":30004},
		 "cpu_cores":4,"memory_mb":4096,"disk_mb":8192,"disk_used_mb":608,
		 "system_image":"/mmc/tebox/user-images/obric/system.img",
		 "vendor_image":"/mmc/tebox/user-images/obric/vendor.img",
		 "initramfs_image":"/mmc/tebox/user-images/obric/initramfs.img"}]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	res, err := NewInstanceClient(srv.Listener.Addr().String()).List(context.Background())
	if err != nil {
		t.Fatalf("List 失败: %v", err)
	}
	if len(res.Instances) != 1 {
		t.Fatalf("实例数不符: %d", len(res.Instances))
	}
	info := CacheItemFromInstance(res.Instances[0], "10.0.0.1", NewV4Indexer())

	if info.AdbPort != 15362 {
		t.Errorf("adbPort 未透传: %d", info.AdbPort)
	}
	if info.PID != 20 {
		t.Errorf("pid 未透传: %d", info.PID)
	}
	if info.DiskUsageMB != 608 {
		t.Errorf("diskUsageMB 未透传: %d", info.DiskUsageMB)
	}
	if info.Variant != "obric" {
		t.Errorf("variant 未透传: %q", info.Variant)
	}
	if info.SystemImage != "/mmc/tebox/user-images/obric/system.img" ||
		info.VendorImage != "/mmc/tebox/user-images/obric/vendor.img" ||
		info.InitramfsImage != "/mmc/tebox/user-images/obric/initramfs.img" {
		t.Errorf("三件套未透传: %q / %q / %q", info.SystemImage, info.VendorImage, info.InitramfsImage)
	}
	hp := info.HostPorts
	if hp == nil {
		t.Fatal("hostPorts 未透传（应为非 nil）")
	}
	if hp.Adb != 30000 || hp.Grpc != 30001 || hp.Cast != 30002 || hp.Audio != 30003 || hp.Control != 30004 {
		t.Errorf("hostPorts 字段不符: %+v", hp)
	}
	// 既有字段仍正确（回归）
	if info.CPUQuota != 4 || info.DiskQuotaMB != 8192 || info.MemLimit != 4096<<20 {
		t.Errorf("资源配额字段不符: %+v", info)
	}
}

// 非云机实例（host_ports=null）：HostPorts 保持 nil，详情字段仍透传。
func TestCacheItemFromInstanceNullHostPorts(t *testing.T) {
	body := `{"code":0,"message":"ok","data":{"total":1,"instances":[
		{"backend":"default","id":"origin-1","state":"stopped","adb_port":5555,"pid":0,"host_ports":null,"cpu_cores":2}]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	res, err := NewInstanceClient(srv.Listener.Addr().String()).List(context.Background())
	if err != nil {
		t.Fatalf("List 失败: %v", err)
	}
	info := CacheItemFromInstance(res.Instances[0], "10.0.0.1", NewV4Indexer())
	if info.HostPorts != nil {
		t.Errorf("host_ports=null 应为 nil: %+v", info.HostPorts)
	}
	if info.AdbPort != 5555 || info.CPUQuota != 2 {
		t.Errorf("详情字段不符: %+v", info)
	}
}
