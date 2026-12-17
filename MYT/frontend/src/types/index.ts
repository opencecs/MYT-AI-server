// 全局共享类型定义（设备/容器/镜像/坑位等领域模型）。

export interface DeviceState {
  ip: string
  device_type: string
  device_id: string
  device_name: string
  version: string
  port?: number
  state: number     // 0=在线, 1=离线, 2=认证失败
  order: number     // 0=未勾选, >0=勾选顺序
  disk_used?: number
  disk_total?: number
  mem_used?: number
  mem_total?: number
  bind_status?: number // 0=未绑定, 1=已绑定, 2=被绑定
  super_sdk_ready?: boolean // v2 模式：超级 SDK（81）就绪状态；缺省=未就绪或未知
  /** local 模式：主机活着但 HTTP/WS 复核连续失败（device_state_reporter 维护，恢复即清） */
  sdk_unreachable?: boolean
  host_type?: string // 主机付费属性（UDP 回复前缀）：lgcloud=免费版, lgcloudpro=专业版
}

export type ViewMode = 'screenshot' | 'slot'
export type Orientation = 'portrait' | 'landscape'

export interface MirrorItem {
  id: string
  name: string
  url: string
  /** 适配机型（单值，V1 接口字段；v2 过滤分支使用） */
  ttype?: string
  ttype2: string[]
  os_ver: string
  sys_ver: string
  sys_ver_des: string
  udesc: string
  /** 0=免费镜像, 1=付费(专业版)——V1 接口字段（v2 展示「专业版」后缀用） */
  type?: number
  /** 显示排序（降序）——V1 接口字段（v2 排序用） */
  sort?: number
}

export interface SavedMirror {
  id: string
  name: string
  url: string
  ttype2: string
  os_ver: string
  sys_ver: string
  sys_ver_des: string
  udesc: string
  saved_at: string
}

export interface PushResult {
  deviceIP: string
  success: boolean
  error?: string
}

export interface AndroidInfo {
  id: string
  name: string
  status: string
  image: string
  indexNum: number
  deviceId: string
  ip: string
  networkName?: string
  containerIP?: string
  portBindings?: Record<string, { HostIp: string; HostPort: string }[]>
  modelPath?: string
  cpuUsage?: number   // 容器 CPU 占用百分比（running 时有效）
  memUsage?: number   // 容器内存使用量（字节，running 时有效）
  memLimit?: number   // 容器内存上限（字节，0=无限制）
  diskUsage?: number  // 容器磁盘使用量（字节，running 时有效）
  /** 容器标签（设备端下发：WS 快照/周期推送 + REST /android 同源）；旧本地坑位标签已停止消费 */
  tags?: string[]
  /** 实例形态（设备端 GET /android 下发）："V3"=模拟器、"V2"=容器；旧固件缺失为空，按镜像 URL 反查 */
  androidType?: string
  /** 资源配额（V4 专属：WS snapshot / REST 列表下发，修改配置弹窗预填用）；V3 恒为 0/undefined */
  cpuQuota?: number
  diskQuotaMB?: number
  diskUsageMB?: number
  variant?: string
  hostPorts?: { adb: number; grpc: number; cast: number; audio: number; control: number }
  /** 设备档案（V4 专属：WS snapshot 下发 / configure 后乐观回填）。V3 恒为 undefined */
  profile?: AndroidProfile
}

/** 云机设备档案（V4 tobox_player DeviceProfile，字段 snake_case 与服务端一致） */
export interface AndroidProfile {
  latitude: number
  longitude: number
  country: string
  operator_numeric: string
  operator_name: string
  cell_id: string
  phone_number: string
  root: boolean
}

export interface SlotExpiry {
  index: number
  expire_time: string
  state: number  // 0=正常, 1=即将到期, 2=已过期
}

export interface SlotInfo {
  index: number
  expire_time: string
  status: string
  state: number
}

export interface VpcNode {
  id: number
  protocol: string
  remarks: string
  profile: string
}

/** VPC 节点配置（PUT /mytVpc 的 profile 字段，完整对齐 Go sdkapi.VpcProfile 与设备端 ProfileItem） */
export interface VpcProfile {
  configType?: number
  subscriptionId?: string
  remarks?: string
  server?: string
  serverPort?: string
  password?: string
  method?: string
  flow?: string
  username?: string
  alterId?: number
  network?: string
  headerType?: string
  host?: string
  path?: string
  seed?: string
  quicSecurity?: string
  quicKey?: string
  mode?: string
  serviceName?: string
  authority?: string
  xhttpMode?: string
  xhttpExtra?: string
  security?: string
  sni?: string
  alpn?: string
  fingerprint?: string
  insecure?: boolean | null
  mldsa65Verify?: string
  publicKey?: string
  shortId?: string
  spiderX?: string
  secretKey?: string
  preSharedKey?: string
  localAddress?: string
  reserved?: string
  mtu?: number
  obfsPassword?: string
  portHopping?: string
  portHoppingInterval?: string
  pinSHA256?: string
  bandwidthDown?: string
  bandwidthUp?: string
  remoteDNS?: boolean
  viaVpcId?: number
  caCert?: string
}

export interface VpcGroup {
  id: number
  alias: string
  url: string
  type: number
  vpcs: { list: VpcNode[] }
}

export interface VpcNodeRule {
  id: number
  containerID: string
  containerIP: string
  containerName: string
  containerState: string
  status: number
  groupName: string
  vpcRemarks: string
  whiteListDns: string[]
  /** 绑定开关（新固件返回）：true-启用（流量走该节点），false-停用（绑定保留，流量直连）。老固件缺省=启用。 */
  enabled?: boolean
  /** 云机坑位号（设备端新字段，老固件缺省 0） */
  indexNum?: number
  /** 代理模式（设备端新字段，老固件缺省空） */
  proxyMode?: string
}

export interface DomainRouteEntry {
  domains: string[]
  vpcID: number
}

export interface DomainRoute {
  routes: DomainRouteEntry[]
}

export interface PrivateNic {
  name: string
  cidr: string
}

export interface PublicNicData {
  gw: string
  subnet: string
  type: 'physical' | 'macvlan'
  isNew: boolean
}

export interface NetworkInfo {
  gateway: string
  networkCIDR: string
  interface: string
}

export interface PhoneModel {
  id: string
  name: string
  android_version: string
}

export interface CountryCode {
  countryName: string
  countryCode: string
}

export interface PhoneModelEntry {
  name: string
  mtimestamp: number
}

export interface DeviceGroup {
  id: string
  name: string
  deviceIds: string[]
  createdAt: string
  updatedAt: string
}

export interface AdbResultItem {
  device_id: string
  success: boolean
  output?: string
  error?: string
}
