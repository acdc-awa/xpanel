package contracts

import "fmt"

// CACertDir 节点上 CA 根证书的落盘目录（与 agent 的 certs_dir 默认值一致）。
const CACertDir = "/etc/xray/certs/ca"

// CACertPath 托管 CA 在节点上的固定路径：
// 主控生成出站 tlsSettings.certificates[].certificateFile 时使用，
// agent 的 push_ca 按同一约定落盘到 <certs_dir>/ca/<id>.crt。
func CACertPath(id uint64) string {
	return fmt.Sprintf("%s/%d.crt", CACertDir, id)
}

// CertStorageKey 服务端证书在节点磁盘上的隔离目录键（cert-<id>）。
// 证书采用不可变模型并允许同域名共存（用于无缝换证过渡），按 ID 隔离可确保同域名新旧证书
// 在同一服务器上不会互相覆盖，且兼容新旧 Agent 的目录名校验规则。
func CertStorageKey(id uint64) string {
	return fmt.Sprintf("cert-%d", id)
}
