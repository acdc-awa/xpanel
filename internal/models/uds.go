package models

import (
	"errors"
	"path"
	"strconv"
	"strings"
)

// maxUDSPathLen 限制 UDS 路径长度不超过 104 字节，规避 Linux sockaddr_un.sun_path 108 字节上限。
const maxUDSPathLen = 104

// IsUDSListen 判断监听地址是否为 Unix Domain Socket（文件路径 /... 或 Linux 抽象命名空间 @...）。
// 与 Xray-core（infra/conf/xray.go + transport/internet/system_listener.go）单源对齐。
func IsUDSListen(listen string) bool {
	s := strings.TrimSpace(listen)
	return strings.HasPrefix(s, "/") || strings.HasPrefix(s, "@")
}

// IsUDS 判断入站是否使用 Unix Domain Socket 监听。
func (inb *Inbound) IsUDS() bool {
	return inb != nil && IsUDSListen(inb.Listen)
}

// StripUDSPerm 剥离文件路径 UDS 末尾的可选权限后缀（如 "/dev/shm/a.sock,0666" → "/dev/shm/a.sock"）；
// 抽象命名空间（@name）或普通地址原样去空白返回。
func StripUDSPerm(listen string) string {
	s := strings.TrimSpace(listen)
	if strings.HasPrefix(s, "/") {
		if idx := strings.IndexByte(s, ','); idx >= 0 {
			return s[:idx]
		}
	}
	return s
}

// NormalizeUDSListen 返回用于同服务器判重的归一化 UDS 键：
// 文件路径去掉 ",perm" 权限后缀并 path.Clean（故 /dev/shm/a.sock 与 /dev/shm/a.sock,0666 判重）；
// 抽象命名空间保留原名（区分大小写）。
func NormalizeUDSListen(listen string) string {
	s := strings.TrimSpace(listen)
	if strings.HasPrefix(s, "/") {
		return path.Clean(StripUDSPerm(s))
	}
	return s
}

// ValidateUDSListen 校验 Unix Domain Socket 监听地址格式：
//   - 文件路径模式（/ 开头）：不可含空白/控制字符或 ..，路径长度 ≤ 104，不能以 / 结尾；
//     可选单一 ",perm" 后缀（3-4 位八进制权限，0000-0777，如 0666 / 0660）。
//   - 抽象命名空间（@ 开头）：@ 后非空，长度 ≤ 104，仅允许字母/数字/._-/@。
func ValidateUDSListen(listen string) error {
	s := strings.TrimSpace(listen)
	if s == "" {
		return errors.New("Unix Domain Socket 监听路径不能为空")
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b <= 0x20 || b == 0x7f {
			return errors.New("Unix Domain Socket 监听路径不能包含空白或控制字符")
		}
	}
	if strings.HasPrefix(s, "/") {
		parts := strings.Split(s, ",")
		if len(parts) > 2 {
			return errors.New("Unix Domain Socket 路径最多包含一个权限后缀（示例：/dev/shm/xray-xhttp.sock,0666）")
		}
		sockPath := parts[0]
		if sockPath == "/" || strings.HasSuffix(sockPath, "/") {
			return errors.New("Unix Domain Socket 路径必须指向具体的 socket 文件，不能以 / 结尾")
		}
		if len(sockPath) > maxUDSPathLen {
			return errors.New("Unix Domain Socket 路径长度不能超过 104 字节")
		}
		for _, seg := range strings.Split(sockPath, "/") {
			if seg == ".." {
				return errors.New("Unix Domain Socket 路径不能包含相对跳级段 ..")
			}
		}
		if len(parts) == 2 {
			perm := parts[1]
			if len(perm) < 3 || len(perm) > 4 {
				return errors.New("Unix Domain Socket 权限后缀格式无效（需为 3-4 位八进制数，如 0666 或 0660）")
			}
			for i := 0; i < len(perm); i++ {
				if perm[i] < '0' || perm[i] > '7' {
					return errors.New("Unix Domain Socket 权限后缀格式无效（需为 3-4 位八进制数，如 0666 或 0660）")
				}
			}
			v, err := strconv.ParseUint(perm, 8, 32)
			if err != nil || v > 0o777 {
				return errors.New("Unix Domain Socket 权限后缀超出范围（0000-0777）")
			}
		}
		return nil
	}
	if strings.HasPrefix(s, "@") {
		if len(s) < 2 {
			return errors.New("抽象 Unix Domain Socket 名称不能为空（示例：@xray-xhttp）")
		}
		if len(s) > maxUDSPathLen {
			return errors.New("抽象 Unix Domain Socket 名称长度不能超过 104 字节")
		}
		for i := 1; i < len(s); i++ {
			b := s[i]
			ok := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') ||
				b == '.' || b == '_' || b == '-' || b == '/' || b == '@'
			if !ok {
				return errors.New("抽象 Unix Domain Socket 名称仅允许字母、数字及 . _ - / @ 字符")
			}
		}
		return nil
	}
	return errors.New("Unix Domain Socket 路径必须以 /（文件路径）或 @（抽象命名空间）开头")
}
