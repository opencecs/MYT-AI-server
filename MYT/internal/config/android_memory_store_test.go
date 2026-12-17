package config

import (
	"reflect"
	"testing"
	"time"
)

func TestAndroidMemoryStoreMatchesManagerAlgorithms(t *testing.T) {
	shared := newTestManager(t)
	memory := NewAndroidMemoryStore()
	seed := []DeviceAndroidResult{{DeviceID: "d1", Androids: []AndroidInfo{{
		ID: "c1", DeviceID: "d1", Name: "phone", Status: "running", IP: "10.0.0.1", ContainerIP: "172.1.0.2",
		PortBindings: map[string][]PortBinding{"9082/tcp": {{HostPort: "30001"}}},
	}}}}
	for _, apply := range []func([]DeviceAndroidResult, time.Time){
		shared.MergeAndroidList, memory.MergeAndroidList,
	} {
		apply(CloneDeviceAndroidResults(seed), time.Time{})
	}
	missingAddress := []DeviceAndroidResult{{DeviceID: "d1", Androids: []AndroidInfo{{
		ID: "c1", DeviceID: "d1", Name: "phone", Status: "running", ContainerIP: "172.1.0.2",
	}}}}
	for _, apply := range []func([]DeviceAndroidResult, time.Time){
		shared.MergeAndroidList, memory.MergeAndroidList,
	} {
		apply(CloneDeviceAndroidResults(missingAddress), time.Now().Add(-time.Second))
	}
	shared.PatchAndroidStatus("d1", "c1", "starting")
	memory.PatchAndroidStatus("d1", "c1", "starting")
	stats := []AndroidStatsPatch{{ContainerID: "c1", CPUUsage: 8, MemUsage: 9, Tags: []string{"A"}}}
	shared.PatchAndroidStats("d1", stats)
	memory.PatchAndroidStats("d1", stats)
	shared.PatchAndroidTags("d1", []string{"phone"}, []string{"B"})
	memory.PatchAndroidTags("d1", []string{"phone"}, []string{"B"})
	shared.PatchAndroidProfile("d1", "c1", &AndroidProfile{Country: "CN"})
	memory.PatchAndroidProfile("d1", "c1", &AndroidProfile{Country: "CN"})
	if got, want := memory.GetAndroidList(), shared.GetAndroidList(); !reflect.DeepEqual(got, want) {
		t.Fatalf("内存域与 shared 算法不一致:\n got=%+v\nwant=%+v", got, want)
	}
	if got := missingAddress[0].Androids[0]; got.IP != "" || got.ContainerIP != "172.1.0.2" {
		t.Fatalf("Merge 输入不应被共享修改: %+v", got)
	}

	shared.RemoveAndroidByContainer("d1", "c1")
	memory.RemoveAndroidByContainer("d1", "c1")
	if got, want := memory.GetAndroidList(), shared.GetAndroidList(); !reflect.DeepEqual(got, want) {
		t.Fatalf("删除算法不一致: got=%+v want=%+v", got, want)
	}
}

func TestAndroidMemoryStoreReturnedListsAreIndependent(t *testing.T) {
	memory := NewAndroidMemoryStore()
	memory.ReplaceAndroidListForDevice("d1", []AndroidInfo{{
		ID: "c1", DeviceID: "d1", IP: "10.0.0.1", Status: "running",
		Tags: []string{"A"}, Profile: &AndroidProfile{Country: "CN"},
		PortBindings: map[string][]PortBinding{"9082/tcp": {{HostPort: "30001"}}},
	}})
	for name, got := range map[string][]AndroidInfo{
		"all": memory.GetAndroidList(), "device": memory.GetAndroidsByDevice("d1"), "running": memory.GetRunningAndroids(),
	} {
		got[0].Tags[0] = "changed"
		got[0].Profile.Country = "US"
		got[0].PortBindings["9082/tcp"][0].HostPort = "changed"
		again := memory.GetAndroidList()
		if again[0].Tags[0] != "A" || again[0].Profile.Country != "CN" || again[0].PortBindings["9082/tcp"][0].HostPort != "30001" {
			t.Fatalf("%s 读取结果与内存缓存共享引用", name)
		}
	}
}
