# api/v3 — 魔云腾设备 V3 SDK

魔云腾云手机设备 V3 版本 API 的 Go SDK 实现。

## 文件结构

| 文件 | 职责 | 函数 |
|---|---|---|
| `api.go` | 类型定义 + 接口声明 | `DeviceV3` interface, 所有 Req/Res 结构体 |
| `client.go` | 控制器 + 认证 + HTTP 传输层 | `New`, `WithAuth`, `doPost`, `doGet`, `doPut`, `doDelete`, `doSSERequest` |
| `androidv2.go` | V2 镜像操作 | `CreateAndroidContainerV2`, `ResetAndroidContainerV2`, `SwitchAndroidImageV2` |
| `androidv3.go` | V3 镜像操作 + 机型/备份 | `CreateAndroidContainer`, `ResetAndroidContainer`, `SwitchAndroidImage`, `SwitchAndroidPhoneModel`, `GetPhoneModel`, `GetCountryCodeList`, `GetPhoneModelBackupList`, `RemovePhoneModelBackup`, `SavePhoneModelBackup`, `ExportPhoneModelBackup`, `ImportPhoneModelBackup` |
| `image.go` | V2/V3 通用镜像管理 | `PullAndroidImage`, `GetDockerImageList`, `RemoveAndroidImage`, `GetAndroidImageTarList`, `RemoveAndroidImageTar`, `ExportAndroidImage`, `DownloadImageTarFile`, `ImportAndroidImage`, `AndroidPruneAllImages` |
| `container.go` | 容器通用操作 | `StartAndroidContainer`, `StopAndroidContainer`, `RestartAndroidContainer`, `DeleteAndroidContainer`, `GetAndroidContainerList`, `RenameAndroidContainer`, `ExportAndroidContainer`, `ImportAndroidContainer`, `SetMacvlan`, `AndroidContainerExec` |

## API 路径对照

### V2 镜像操作（`androidv2.go`）
| 函数 | 方法 | 路径 |
|---|---|---|
| CreateAndroidContainerV2 | POST | `/androidV2` |
| ResetAndroidContainerV2 | PUT | `/androidV2` |
| SwitchAndroidImageV2 | POST | `/androidV2/switchImage` |

### V3 镜像+机型操作（`androidv3.go`）
| 函数 | 方法 | 路径 |
|---|---|---|
| CreateAndroidContainer | POST | `/android` |
| ResetAndroidContainer | PUT | `/android` |
| SwitchAndroidImage | POST | `/android/switchImage` |
| SwitchAndroidPhoneModel | POST | `/android/switchModel` |
| GetPhoneModel | GET | `/android/phoneModel` |
| GetCountryCodeList | GET | `/android/countryCode` |
| GetPhoneModelBackupList | GET | `/android/backup/model` |
| RemovePhoneModelBackup | DELETE | `/android/backup/model` |
| SavePhoneModelBackup | POST | `/android/backup/model` |
| ExportPhoneModelBackup | GET | `/android/backup/modelExport` |
| ImportPhoneModelBackup | POST | `/android/backup/modelImport` |

### 通用镜像管理（`image.go`）
| 函数 | 方法 | 路径 |
|---|---|---|
| PullAndroidImage | POST (SSE) | `/android/pullImage` |
| GetDockerImageList | GET | `/android/image` |
| RemoveAndroidImage | DELETE | `/android/image` |
| GetAndroidImageTarList | GET | `/android/imageTar` |
| RemoveAndroidImageTar | DELETE | `/android/imageTar` |
| ExportAndroidImage | POST | `/android/image/export` |
| DownloadImageTarFile | GET | `/android/image/download` |
| ImportAndroidImage | POST | `/android/image/import` |
| AndroidPruneAllImages | POST | `/android/pruneImages` |

### 容器通用操作（`container.go`）
| 函数 | 方法 | 路径 |
|---|---|---|
| StartAndroidContainer | POST | `/android/start` |
| StopAndroidContainer | POST | `/android/stop` |
| RestartAndroidContainer | POST | `/android/restart` |
| DeleteAndroidContainer | DELETE | `/android` |
| GetAndroidContainerList | GET | `/android` |
| RenameAndroidContainer | POST | `/android/rename` |
| ExportAndroidContainer | POST | `/android/export` |
| ImportAndroidContainer | POST | `/android/import` |
| AndroidContainerExec | POST | `/android/exec` |
| SetMacvlan | POST | `/android/macvlan` |

## 使用示例

```go
// 创建 V3 控制器
device := v3.New("192.168.1.100", v3.WithAuth("admin", "password"))

// 创建 V3 镜像云机
res, err := device.CreateAndroidContainer(ctx, &v3.CreateAndroidContainerReq{...})

// 拉取镜像（带进度回调）
res, err := device.PullAndroidImage(ctx, &v3.PullAndroidImageReq{
    ImageUrl: "https://example.com/image.tar",
}, v3.WithProgress(func(p v3.PullProgress) {
    fmt.Printf("进度: %s %s\n", p.Status, p.Message)
}))
```
