import type { FallbackItem } from '@/api/types'

export type InboundProtocol = 'vless' | 'tunnel' | 'hysteria'
export type InboundNetwork = 'tcp' | 'xhttp' | 'hysteria'
export type InboundSecurity = 'reality' | 'tls' | 'none'

export type Hy2ObfsType = 'none' | 'salamander' | 'gecko'
export type Hy2MasqType = '404' | 'file' | 'proxy' | 'string'
export type Hy2HopMode = 'intervalRemote' | 'perConnRemote'
// 空串 = 自动：服务端上下行带宽都填了才会走 brutal，否则 BBR。
export type Hy2Congestion = '' | 'bbr' | 'reno' | 'brutal' | 'force-brutal'
export type Hy2BbrProfile = '' | 'conservative' | 'standard' | 'aggressive'

export interface HysteriaMasquerade {
  type: Hy2MasqType
  dir: string
  url: string
  rewriteHost: boolean
  xForwarded: boolean
  insecure: boolean
  content: string
  statusCode?: number
  // 表单未覆盖的 masquerade 键（headers 等）原样回写。
  extra?: Record<string, any>
}

// finalmask.quicParams 公共字段（同时被 Hysteria 2 与 XHTTP HTTP/3 消费）。
// 留空/自动 = 不写入 JSON，交由 Xray 内核默认。
export interface QuicParamsFields {
  // 服务端方向（brutalUp=服务端上行=客户端下行；XHTTP H3 仅支持 brutalUp）
  bw_up: string
  bw_down: string
  congestion: Hy2Congestion
  bbr_profile: Hy2BbrProfile
  max_idle_timeout?: number
  max_incoming_streams?: number
  init_stream_receive_window?: number
  max_stream_receive_window?: number
  init_connection_receive_window?: number
  max_connection_receive_window?: number
  disable_path_mtu_discovery: boolean
  disable_gso: boolean
  disable_stateless_reset: boolean
  brutal_disable_loss_compensation: boolean
}

export interface HysteriaConfig extends QuicParamsFields {
  udp_idle_timeout?: number
  // finalmask.udp[type=salamander]
  obfs_type: Hy2ObfsType
  obfs_password: string
  // gecko 分片区间（xray packetSize 是 "min-max" 字符串）
  obfs_min_packet: number
  obfs_max_packet: number
  // finalmask.udp[type=udphop]：仅客户端消费，生成服务端配置时会被剥离
  port_hop_enabled: boolean
  port_hop_mode: Hy2HopMode
  port_hop_ports: string
  port_hop_interval: string
  // 手改 JSON 里其他 finalmask 条目（rand/tcp/filter、未知 udp 类型、自定义 quicParams），
  // 表单只编辑自己认识的字段，其余原样回写，避免保存时静默丢配置。
  finalmaskExtra?: Record<string, any>
  // 服务端伪装站点；mihomo 侧无对应字段（纯服务端能力）。
  masquerade: HysteriaMasquerade
  // hysteriaSettings 下表单未覆盖的键，原样回写。
  hysteriaSettingsExtra?: Record<string, any>
}

export interface TcpConfig {
  header_type: 'none' | 'http'
  request_host: string
  request_path: string
  acceptProxyProtocol: boolean
}

export type XhttpPlacement = '' | 'path' | 'cookie' | 'header' | 'query'
export type XhttpPaddingPlacement = '' | 'cookie' | 'header' | 'query' | 'queryInHeader'
export type XhttpPaddingMethod = '' | 'repeat-x' | 'tokenish'
// packet-up 专属：上行数据放请求体，或拆进 header / cookie。
export type XhttpUplinkDataPlacement = '' | 'auto' | 'body' | 'header' | 'cookie'

export interface XhttpConfig {
  mode: 'auto' | 'packet-up' | 'stream-up' | 'stream-one'
  path: string
  host: string
  // 区间类字段在 xray 里是 Int32Range：只接受 "a-b" 字符串或整数，写成 {from,to} 会拒绝加载。
  xPaddingBytes: string
  sessionIDPlacement: XhttpPlacement
  sessionIDKey: string
  sessionIDLength: string
  sessionIDTable: string
  paddingObfsMode: boolean
  paddingKey: string
  paddingHeader: string
  paddingPlacement: XhttpPaddingPlacement
  paddingMethod: XhttpPaddingMethod
  noSSEHeader: boolean
  scMaxBufferedPosts?: number
  scStreamUpServerSecs: string
  serverMaxHeaderBytes?: number
  // 客户端请求头（不得含 Host：xray 硬拒，host 走独立字段）。
  headers: Array<{ key: string; value: string }>
  // stream-up / stream-one：关闭 Content-Type: application/grpc 伪装头。
  noGRPCHeader: boolean
  // packet-up：单个 POST 上限与服务端最小上发间隔（区间或整数）。
  scMaxEachPostBytes: string
  scMinPostsIntervalMs: string
  // packet-up：上行 HTTP 方法；GET 只允许 packet-up。
  uplinkHTTPMethod: string
  seqPlacement: XhttpPlacement
  seqKey: string
  // packet-up：上行数据位置；header/cookie 只允许 packet-up。
  uplinkDataPlacement: XhttpUplinkDataPlacement
  uplinkDataKey: string
  uplinkChunkSize: string
  // xray 的 xmux 留空即由内核补 maxConnections=3 等默认值；显式写时必须整组写全。
  xmuxEnabled: boolean
  xmuxMaxConnections: string
  xmuxMaxConcurrency: string
  xmuxMaxRequestTimes: string
  xmuxMaxReusableSecs: string
  xmuxCMaxReuseTimes: string
  xmuxHKeepAlivePeriod: string
  // 表单未覆盖的 xhttpSettings 键（extra/downloadSettings/h2Params 等）原样回写。
  rawExtra?: Record<string, any>
  // xray 的 xhttp 传输没有 acceptProxyProtocol（只有 tcp/ws/httpupgrade/sockopt 有），
  // 不再提供该开关；需要接收 PROXY Protocol 时用安全层的 sockopt 统一配置。
}

export interface TlsConfig {
  cert_id: number
  server_name: string
  alpn: string
  cert_file: string
  key_file: string
  cipher_suites: string
  min_version: string
  max_version: string
  // 「跳过客户端证书校验」（allow_insecure）等客户端 TLS 参数已统一迁至接入点 client_tls，
  // 入站服务端 TLS 配置不再持有客户端校验项。
  reject_unknown_sni: boolean
  // 显式控制客户端订阅默认是否下发 Pin SHA-256（undefined=历史未配置，按证书来源兼容）
  client_pin?: boolean
  // 本地路径证书（未绑定托管证书）开启 client_pin 时手填的叶子 SHA-256 指纹
  pinned_peer_cert_sha256: string
  // 历史遗留：入站曾允许配置 usage=verify 的 CA 证书（服务端不消费）。
  // 控件已移除，仅原样回写，避免存量配置在保存时丢字段。
  legacy_verify_certs: any[]
  // 手写 JSON 里的内联证书（certificate/key 数组，非文件路径）：表单不编辑，
  // 但保存时必须原样带回，否则存量配置会被静默清空。
  legacy_inline_certs: any[]
}

export interface SockoptConfig {
  enabled: boolean
  tcp_fast_open: boolean
  tcp_fast_open_qlen?: number
  tcp_congestion: string
  tcp_mptcp: boolean
  tcp_keep_alive_idle?: number
  tcp_keep_alive_interval?: number
  tcp_user_timeout?: number
  // 接收 PROXY Protocol 只在传输层（tcpSettings.acceptProxyProtocol）维护一个开关，
  // sockopt 不再重复提供（xray 运行时对两者取 OR，双开关会出现「关不掉」的假象）。
  mark?: number
  tproxy: 'off' | 'tproxy' | 'redirect'
  /** v6only：监听 `::` 时只接受 IPv6（默认双栈）；仅在 listen 为 `::` 时生效 */
  v6only: boolean
  /** 表单未提供的 sockopt 子键（tcpMaxSeg / tcpWindowClamp / interface / tcpNoDelay…），
   *  保存时原样回写——否则手改过的配置编辑一次就丢。 */
  extra?: Record<string, any>
}


export interface RealityConfig {
  dest: string
  server_name: string
  short_id: string
  private_key: string
  public_key: string
  min_client_ver: string
  max_client_ver: string
  max_time_diff: number
}

export interface VlessConfig {
  flow: string
  fallbacks: FallbackItem[]
  decryption?: string
}

export interface TunnelConfig {
  // 草稿不是独立模式：引用入站但未选择目标即草稿。
  target_mode: 'inbound' | 'manual'
  target_inbound_id?: number
  target_address?: string
  target_port?: number
  network: string // 'tcp,udp' | 'tcp' | 'udp'
  proxy_protocol?: boolean // 是否向目标发送 PROXY Protocol v2
}

export function copyText(txt: string) {
  if (!txt) return
  if (navigator?.clipboard?.writeText) {
    navigator.clipboard.writeText(txt)
  }
}
