package certutil

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"strings"
	"time"

	"github.com/acdc-awa/xpanel-node/pkg/tlscert"
)

// 支持生成的密钥类型常量（ECDSA P-256 与 Ed25519 已废除，不再允许用于生成新证书）
const (
	KeyTypeECDSAP384 = "ecdsa_p384"
	KeyTypeRSA2048   = "rsa_2048"
	KeyTypeRSA4096   = "rsa_4096"

	// DefaultKeyType 面板生成证书时的默认密钥算法
	DefaultKeyType = KeyTypeECDSAP384

	// 以下算法已废除，仅保留用于 DetectKeyType 识别外部导入的已有证书
	KeyTypeECDSAP256 = "ecdsa_p256"
	KeyTypeECDSAP521 = "ecdsa_p521"
	KeyTypeEd25519   = "ed25519"
)

// IsSupportedGenKeyType 判断密钥类型是否允许用于生成新证书。
func IsSupportedGenKeyType(keyType string) bool {
	switch strings.ToLower(strings.TrimSpace(keyType)) {
	case KeyTypeECDSAP384, KeyTypeRSA2048, KeyTypeRSA4096:
		return true
	default:
		return false
	}
}

// CAGenRequest 生成根 CA 请求
type CAGenRequest struct {
	CommonName   string `json:"common_name"`
	Organization string `json:"organization"`
	Country      string `json:"country"`
	KeyType      string `json:"key_type"`   // 默认 ecdsa_p384
	ValidDays    int    `json:"valid_days"` // 默认 3650 (10年)
}

// CAGenResult 生成根 CA 返回结果
type CAGenResult struct {
	CertPEM      string    `json:"cert_pem"`
	KeyPEM       string    `json:"key_pem"`
	CommonName   string    `json:"common_name"`
	Organization string    `json:"organization"`
	Country      string    `json:"country"`
	NotAfter     time.Time `json:"not_after"`
	KeyType      string    `json:"key_type"`
}

// CertSignRequest 基于 CA 签发服务端证书请求
type CertSignRequest struct {
	CommonName   string   `json:"common_name"`
	SANDNS       []string `json:"san_dns"` // DNSNames
	SANIP        []string `json:"san_ip"`  // IPAddresses
	Organization string   `json:"organization"`
	Country      string   `json:"country"`
	KeyType      string   `json:"key_type"`   // 默认 ecdsa_p384
	ValidDays    int      `json:"valid_days"` // 默认 365
}

// CertSignResult 签发服务端证书返回结果
type CertSignResult struct {
	FullchainPEM string    `json:"fullchain_pem"` // leaf + ca
	LeafCertPEM  string    `json:"leaf_cert_pem"` // 仅 leaf
	KeyPEM       string    `json:"key_pem"`
	PinSHA256    string    `json:"pin_sha256"` // leaf DER SHA-256 (hex)
	NotAfter     time.Time `json:"not_after"`
	KeyType      string    `json:"key_type"`
}

// SelfSignedRequest 自签证书高级生成请求
type SelfSignedRequest struct {
	CommonName   string   `json:"common_name"`
	SANDNS       []string `json:"san_dns"`
	SANIP        []string `json:"san_ip"`
	Organization string   `json:"organization"`
	Country      string   `json:"country"`
	KeyType      string   `json:"key_type"`   // 默认 ecdsa_p384
	ValidDays    int      `json:"valid_days"` // 默认 3650
}

// CAInfo 解析 CA 证书信息
type CAInfo struct {
	CommonName   string
	Organization string
	Country      string
	NotAfter     time.Time
	KeyType      string
	IsCA         bool
}

// CertChainItem 证书链中的上级 CA 简要信息（不含私钥）。
type CertChainItem struct {
	CommonName   string
	Organization string
	IssuerCN     string
	KeyType      string
	NotBefore    time.Time
	NotAfter     time.Time
	IsCA         bool
}

// CertDetails 叶子证书元数据与上级 CA 链信息（供 API 展示，不含私钥）。
type CertDetails struct {
	CommonName         string
	Organization       string
	Country            string
	SANDNS             []string
	SANIP              []string
	KeyType            string
	SignatureAlgorithm string
	NotBefore          time.Time
	NotAfter           time.Time
	SerialNumber       string
	IssuerCN           string
	IssuerO            string
	IsCA               bool
	Chain              []CertChainItem // certs[1:] 上级 CA 链
}

// InspectCertChain 解析证书链中的叶子证书及上级 CA 信息。
func InspectCertChain(certPEM string) (*CertDetails, error) {
	certs, err := tlscert.ParseChain(certPEM)
	if err != nil {
		return nil, err
	}
	leaf := certs[0]
	org := ""
	if len(leaf.Subject.Organization) > 0 {
		org = leaf.Subject.Organization[0]
	}
	country := ""
	if len(leaf.Subject.Country) > 0 {
		country = leaf.Subject.Country[0]
	}
	issuerO := ""
	if len(leaf.Issuer.Organization) > 0 {
		issuerO = leaf.Issuer.Organization[0]
	}
	sanDNS := make([]string, 0, len(leaf.DNSNames))
	for _, d := range leaf.DNSNames {
		if t := strings.TrimSpace(d); t != "" {
			sanDNS = append(sanDNS, t)
		}
	}
	sanIP := make([]string, 0, len(leaf.IPAddresses))
	for _, ip := range leaf.IPAddresses {
		if ip != nil {
			sanIP = append(sanIP, ip.String())
		}
	}
	chain := make([]CertChainItem, 0, len(certs)-1)
	for _, ca := range certs[1:] {
		caOrg := ""
		if len(ca.Subject.Organization) > 0 {
			caOrg = ca.Subject.Organization[0]
		}
		chain = append(chain, CertChainItem{
			CommonName:   ca.Subject.CommonName,
			Organization: caOrg,
			IssuerCN:     ca.Issuer.CommonName,
			KeyType:      DetectKeyType(ca.PublicKey),
			NotBefore:    ca.NotBefore,
			NotAfter:     ca.NotAfter,
			IsCA:         ca.IsCA,
		})
	}
	return &CertDetails{
		CommonName:         leaf.Subject.CommonName,
		Organization:       org,
		Country:            country,
		SANDNS:             sanDNS,
		SANIP:              sanIP,
		KeyType:            DetectKeyType(leaf.PublicKey),
		SignatureAlgorithm: leaf.SignatureAlgorithm.String(),
		NotBefore:          leaf.NotBefore,
		NotAfter:           leaf.NotAfter,
		SerialNumber:       formatSerialHex(leaf.SerialNumber),
		IssuerCN:           leaf.Issuer.CommonName,
		IssuerO:            issuerO,
		IsCA:               leaf.IsCA,
		Chain:              chain,
	}, nil
}

func formatSerialHex(serial *big.Int) string {
	if serial == nil {
		return ""
	}
	b := serial.Bytes()
	if len(b) == 0 {
		return "00"
	}
	parts := make([]string, len(b))
	for i, v := range b {
		parts[i] = fmt.Sprintf("%02X", v)
	}
	return strings.Join(parts, ":")
}

// ExtractPrimaryDomain 从叶子证书自动提取主标识域名/IP（用于外部上传无需手填域名）。
// 优先顺序：首个合法 SAN DNS → 合法 Subject CN → 首个 SAN IP。
func ExtractPrimaryDomain(certPEM string) (string, error) {
	leaf, err := tlscert.ParseLeaf(certPEM)
	if err != nil {
		return "", err
	}
	for _, d := range leaf.DNSNames {
		cand := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(d), "."))
		if cand != "" && tlscert.DomainRe.MatchString(cand) && !strings.Contains(cand, "..") {
			return cand, nil
		}
	}
	cn := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(leaf.Subject.CommonName), "."))
	if cn != "" && tlscert.DomainRe.MatchString(cn) && !strings.Contains(cn, "..") {
		return cn, nil
	}
	for _, ip := range leaf.IPAddresses {
		if ip != nil {
			s := ip.String()
			if tlscert.DomainRe.MatchString(s) {
				return s, nil
			}
		}
	}
	return "", errors.New("无法从叶子证书中提取有效的 CN 或 SAN（域名/IP）")
}

// generateKeyPair 根据 KeyType 生成私钥与公钥
func generateKeyPair(keyType string) (crypto.PrivateKey, crypto.PublicKey, string, error) {
	norm := strings.ToLower(strings.TrimSpace(keyType))
	if norm == "" {
		norm = DefaultKeyType
	}
	switch norm {
	case KeyTypeECDSAP384:
		k, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
		if err != nil {
			return nil, nil, "", err
		}
		return k, &k.PublicKey, KeyTypeECDSAP384, nil
	case KeyTypeRSA2048:
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			return nil, nil, "", err
		}
		return k, &k.PublicKey, KeyTypeRSA2048, nil
	case KeyTypeRSA4096:
		k, err := rsa.GenerateKey(rand.Reader, 4096)
		if err != nil {
			return nil, nil, "", err
		}
		return k, &k.PublicKey, KeyTypeRSA4096, nil
	case KeyTypeECDSAP256, KeyTypeEd25519:
		return nil, nil, "", fmt.Errorf("密钥算法 %s 已废除，请改用 ECDSA P-384 或 RSA", keyType)
	default:
		return nil, nil, "", fmt.Errorf("不支持的密钥类型: %s", keyType)
	}
}

// encodePrivateKeyToPEM 将私钥序列化为 PKCS8 PEM 格式
func encodePrivateKeyToPEM(key crypto.PrivateKey) (string, error) {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", fmt.Errorf("序列化私钥失败: %w", err)
	}
	block := &pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: der,
	}
	return string(pem.EncodeToMemory(block)), nil
}

// ParsePrivateKey 解析私钥 PEM（兼容 PKCS8, PKCS1, EC）
func ParsePrivateKey(keyPEM string) (crypto.PrivateKey, error) {
	block, _ := pem.Decode([]byte(keyPEM))
	if block == nil {
		return nil, errors.New("私钥 PEM 解析失败，未找到有效块")
	}
	if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	if k, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	return nil, errors.New("无法识别的私钥格式（支持 PKCS8/PKCS1/EC）")
}

// ParseCertificate 解析首张证书
func ParseCertificate(certPEM string) (*x509.Certificate, error) {
	block, _ := pem.Decode([]byte(certPEM))
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("证书 PEM 解析失败，未找到有效 CERTIFICATE 块")
	}
	return x509.ParseCertificate(block.Bytes)
}

// DetectKeyType 判断公钥类型
func DetectKeyType(pub crypto.PublicKey) string {
	switch p := pub.(type) {
	case *ecdsa.PublicKey:
		switch p.Curve {
		case elliptic.P256():
			return KeyTypeECDSAP256
		case elliptic.P384():
			return KeyTypeECDSAP384
		case elliptic.P521():
			return KeyTypeECDSAP521
		default:
			return "ecdsa"
		}
	case *rsa.PublicKey:
		if p.N.BitLen() == 2048 {
			return KeyTypeRSA2048
		} else if p.N.BitLen() == 4096 {
			return KeyTypeRSA4096
		}
		return fmt.Sprintf("rsa_%d", p.N.BitLen())
	case ed25519.PublicKey:
		return KeyTypeEd25519
	default:
		return "unknown"
	}
}

// GenerateCA 生成根 CA
func GenerateCA(req CAGenRequest) (*CAGenResult, error) {
	priv, pub, actualKeyType, err := generateKeyPair(req.KeyType)
	if err != nil {
		return nil, err
	}

	days := req.ValidDays
	if days <= 0 {
		days = 3650 // 默认 10 年
	}

	serialNumber, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, fmt.Errorf("生成序列号失败: %w", err)
	}

	subject := pkix.Name{
		CommonName: req.CommonName,
	}
	if req.Organization != "" {
		subject.Organization = []string{req.Organization}
	}
	if req.Country != "" {
		subject.Country = []string{req.Country}
	}

	notBefore := time.Now().Add(-1 * time.Hour)
	notAfter := time.Now().Add(time.Duration(days) * 24 * time.Hour)

	tmpl := x509.Certificate{
		SerialNumber:          serialNumber,
		Subject:               subject,
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        false,
	}

	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, pub, priv)
	if err != nil {
		return nil, fmt.Errorf("签发 CA 证书失败: %w", err)
	}

	certPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM, err := encodePrivateKeyToPEM(priv)
	if err != nil {
		return nil, err
	}

	return &CAGenResult{
		CertPEM:      certPEM,
		KeyPEM:       keyPEM,
		CommonName:   req.CommonName,
		Organization: req.Organization,
		Country:      req.Country,
		NotAfter:     notAfter,
		KeyType:      actualKeyType,
	}, nil
}

// SignServerCert 使用 CA 签发服务端证书
func SignServerCert(caCertPEM, caKeyPEM string, req CertSignRequest) (*CertSignResult, error) {
	caCert, err := ParseCertificate(caCertPEM)
	if err != nil {
		return nil, fmt.Errorf("解析 CA 证书失败: %w", err)
	}
	if !caCert.IsCA {
		return nil, errors.New("提供的证书不是 CA 证书（IsCA 为 false）")
	}
	// 过期的 CA 不能再签发：旧实现只把 leaf 的 NotAfter 夹到 CA 的 NotAfter，
	// CA 已过期时会「成功」产出一张出生即过期的证书。
	now := time.Now()
	if now.After(caCert.NotAfter) {
		return nil, fmt.Errorf("CA 证书已于 %s 过期，无法签发", caCert.NotAfter.Format("2006-01-02 15:04"))
	}
	if now.Add(5 * time.Minute).Before(caCert.NotBefore) {
		return nil, fmt.Errorf("CA 证书尚未生效（NotBefore=%s）", caCert.NotBefore.Format("2006-01-02 15:04"))
	}
	if caCert.KeyUsage != 0 && caCert.KeyUsage&x509.KeyUsageCertSign == 0 {
		return nil, errors.New("CA 证书未声明 KeyUsageCertSign，无法签发")
	}

	caKey, err := ParsePrivateKey(caKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("解析 CA 私钥失败: %w", err)
	}
	caSigner, ok := caKey.(crypto.Signer)
	if !ok {
		return nil, fmt.Errorf("不支持的 CA 私钥类型: %T", caKey)
	}
	if !tlscert.PublicKeysEqual(caCert.PublicKey, caSigner.Public()) {
		return nil, errors.New("CA 私钥与 CA 证书不匹配")
	}

	leafPriv, leafPub, actualKeyType, err := generateKeyPair(req.KeyType)
	if err != nil {
		return nil, err
	}

	days := req.ValidDays
	if days <= 0 {
		days = 365
	}

	serialNumber, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, fmt.Errorf("生成序列号失败: %w", err)
	}

	subject := pkix.Name{
		CommonName: req.CommonName,
	}
	if req.Organization != "" {
		subject.Organization = []string{req.Organization}
	}
	if req.Country != "" {
		subject.Country = []string{req.Country}
	}

	notBefore := time.Now().Add(-1 * time.Hour)
	notAfter := time.Now().Add(time.Duration(days) * 24 * time.Hour)
	if notAfter.After(caCert.NotAfter) {
		notAfter = caCert.NotAfter // 不能超过 CA 到期时间
	}

	// 整理 SAN（严格按输入写入，校验格式并去重；不隐式附带裸域）
	dnsNames, ipAddresses, err := buildSANs(req.CommonName, req.SANDNS, req.SANIP)
	if err != nil {
		return nil, err
	}

	tmpl := x509.Certificate{
		SerialNumber:          serialNumber,
		Subject:               subject,
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		IsCA:                  false,
		DNSNames:              dnsNames,
		IPAddresses:           ipAddresses,
	}

	der, err := x509.CreateCertificate(rand.Reader, &tmpl, caCert, leafPub, caKey)
	if err != nil {
		return nil, fmt.Errorf("签发服务端证书失败: %w", err)
	}

	leafCertPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM, err := encodePrivateKeyToPEM(leafPriv)
	if err != nil {
		return nil, err
	}

	// 组装 fullchain：leaf + CA 证书
	fullchainPEM := strings.TrimSpace(leafCertPEM) + "\n" + strings.TrimSpace(caCertPEM) + "\n"

	// 计算 leaf 证书 PinSHA256 (hex)
	sum := sha256.Sum256(der)
	pinHex := hex.EncodeToString(sum[:])

	return &CertSignResult{
		FullchainPEM: fullchainPEM,
		LeafCertPEM:  leafCertPEM,
		KeyPEM:       keyPEM,
		PinSHA256:    pinHex,
		NotAfter:     notAfter,
		KeyType:      actualKeyType,
	}, nil
}

// GenerateCustomSelfSigned 生成高级自签证书
func GenerateCustomSelfSigned(req SelfSignedRequest) (*CertSignResult, error) {
	priv, pub, actualKeyType, err := generateKeyPair(req.KeyType)
	if err != nil {
		return nil, err
	}

	days := req.ValidDays
	if days <= 0 {
		days = 3650
	}

	serialNumber, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, fmt.Errorf("生成序列号失败: %w", err)
	}

	subject := pkix.Name{
		CommonName: req.CommonName,
	}
	if req.Organization != "" {
		subject.Organization = []string{req.Organization}
	} else {
		subject.Organization = []string{"xray-panel relay"}
	}
	if req.Country != "" {
		subject.Country = []string{req.Country}
	}

	notBefore := time.Now().Add(-1 * time.Hour)
	notAfter := time.Now().Add(time.Duration(days) * 24 * time.Hour)

	dnsNames, ipAddresses, err := buildSANs(req.CommonName, req.SANDNS, req.SANIP)
	if err != nil {
		return nil, err
	}

	tmpl := x509.Certificate{
		SerialNumber:          serialNumber,
		Subject:               subject,
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		IsCA:                  true, // 自签证书标记 IsCA=true 兼容作为信任锚点；不置 CertSign：它只服务 TLS，不签发任何证书。
		DNSNames:              dnsNames,
		IPAddresses:           ipAddresses,
	}

	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, pub, priv)
	if err != nil {
		return nil, fmt.Errorf("生成自签证书失败: %w", err)
	}

	certPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM, err := encodePrivateKeyToPEM(priv)
	if err != nil {
		return nil, err
	}

	sum := sha256.Sum256(der)
	pinHex := hex.EncodeToString(sum[:])

	return &CertSignResult{
		FullchainPEM: certPEM,
		LeafCertPEM:  certPEM,
		KeyPEM:       keyPEM,
		PinSHA256:    pinHex,
		NotAfter:     notAfter,
		KeyType:      actualKeyType,
	}, nil
}

// ParseCACertInfo 解析 CA 证书详情
func ParseCACertInfo(certPEM string) (*CAInfo, error) {
	cert, err := ParseCertificate(certPEM)
	if err != nil {
		return nil, err
	}
	org := ""
	if len(cert.Subject.Organization) > 0 {
		org = cert.Subject.Organization[0]
	}
	country := ""
	if len(cert.Subject.Country) > 0 {
		country = cert.Subject.Country[0]
	}
	return &CAInfo{
		CommonName:   cert.Subject.CommonName,
		Organization: org,
		Country:      country,
		NotAfter:     cert.NotAfter,
		KeyType:      DetectKeyType(cert.PublicKey),
		IsCA:         cert.IsCA,
	}, nil
}

// ValidateCAPair 校验证书与私钥匹配性
func ValidateCAPair(certPEM, keyPEM string) error {
	cert, err := ParseCertificate(certPEM)
	if err != nil {
		return err
	}
	if !cert.IsCA {
		return errors.New("该证书未包含 CA 标记 (BasicConstraints.IsCA=true)")
	}
	if strings.TrimSpace(keyPEM) == "" {
		return nil // 无私钥（纯公钥验签 CA 模式）
	}
	key, err := ParsePrivateKey(keyPEM)
	if err != nil {
		return err
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return fmt.Errorf("不支持的私钥类型: %T", key)
	}
	if !tlscert.PublicKeysEqual(cert.PublicKey, signer.Public()) {
		return errors.New("CA 证书与私钥公钥不匹配")
	}
	return nil
}

// ValidateServerCert 校验「准备下发到节点」的服务端证书的语义：
// 有效期、domain 是否被 SAN 覆盖、公钥强度。
// PEM 语法与公私钥配对由调用方另行校验（见 tlscert.ValidatePair）。
func ValidateServerCert(certPEM, domain string) error {
	leaf, err := ParseCertificate(certPEM)
	if err != nil {
		return err
	}
	now := time.Now()
	if now.After(leaf.NotAfter) {
		return fmt.Errorf("证书已于 %s 过期", leaf.NotAfter.Format("2006-01-02 15:04"))
	}
	// 允许 5 分钟时钟偏差：证书通常以签发时刻作为 NotBefore。
	if now.Add(5 * time.Minute).Before(leaf.NotBefore) {
		return fmt.Errorf("证书尚未生效（NotBefore=%s）", leaf.NotBefore.Format("2006-01-02 15:04"))
	}
	if !certCoversDomain(leaf, domain) {
		return fmt.Errorf("证书 SAN 未覆盖 %q", domain)
	}
	return validatePublicKeyStrength(leaf.PublicKey)
}

// certCoversDomain 判断证书 SAN 是否覆盖 domain：IP 走 IPAddresses 精确匹配，
// 域名支持精确匹配与最左一级通配（*.example.com）。
func certCoversDomain(cert *x509.Certificate, domain string) bool {
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	if ip := net.ParseIP(host); ip != nil {
		for _, candidate := range cert.IPAddresses {
			if candidate.Equal(ip) {
				return true
			}
		}
		return false
	}
	for _, pattern := range cert.DNSNames {
		if dnsNameMatches(strings.ToLower(strings.TrimSuffix(pattern, ".")), host) {
			return true
		}
	}
	return false
}

// dnsNameMatches 精确匹配，或通配只覆盖一层子域：
// *.example.com 覆盖 a.example.com，不覆盖 example.com 与 a.b.example.com。
func dnsNameMatches(pattern, host string) bool {
	if pattern == host {
		return true
	}
	suffix, ok := strings.CutPrefix(pattern, "*.")
	if !ok {
		return false
	}
	left, ok := strings.CutSuffix(host, "."+suffix)
	return ok && left != "" && !strings.Contains(left, ".")
}

// validatePublicKeyStrength 拒绝已被现代 TLS 淘汰的密钥：RSA < 2048、
// P-224 等非常规曲线。Ed25519 长度固定，仅做完整性检查。
func validatePublicKeyStrength(pub crypto.PublicKey) error {
	switch k := pub.(type) {
	case *rsa.PublicKey:
		if k.N.BitLen() < 2048 {
			return fmt.Errorf("RSA 密钥仅 %d 位，不足 2048 位", k.N.BitLen())
		}
	case *ecdsa.PublicKey:
		switch k.Curve {
		case elliptic.P256(), elliptic.P384(), elliptic.P521():
		default:
			name := "unknown"
			if params := k.Curve.Params(); params != nil {
				name = params.Name
			}
			return fmt.Errorf("不支持的椭圆曲线 %s", name)
		}
	case ed25519.PublicKey:
		if len(k) != ed25519.PublicKeySize {
			return errors.New("Ed25519 公钥长度非法")
		}
	default:
		return fmt.Errorf("不支持的证书公钥类型 %T", pub)
	}
	return nil
}

func buildSANs(commonName string, extraDNS, extraIP []string) ([]string, []net.IP, error) {
	dnsNames := make([]string, 0, len(extraDNS)+1)
	var ipAddresses []net.IP
	seenIP := map[string]bool{}
	addIP := func(ip net.IP) {
		key := ip.String()
		if !seenIP[key] {
			seenIP[key] = true
			ipAddresses = append(ipAddresses, ip)
		}
	}

	cn := strings.TrimSpace(commonName)
	if cn != "" {
		if ip := net.ParseIP(cn); ip != nil {
			addIP(ip)
		} else if !strings.Contains(cn, " ") {
			dnsNames = append(dnsNames, cn)
		}
	}
	for _, d := range extraDNS {
		trimmed := strings.TrimSpace(d)
		if trimmed == "" {
			continue
		}
		if !tlscert.DomainRe.MatchString(trimmed) || strings.Contains(trimmed, "..") {
			return nil, nil, fmt.Errorf("无效的 SAN DNS 域名: %q", trimmed)
		}
		if !contains(dnsNames, trimmed) {
			dnsNames = append(dnsNames, trimmed)
		}
	}
	for _, ipStr := range extraIP {
		trimmed := strings.TrimSpace(ipStr)
		if trimmed == "" {
			continue
		}
		ip := net.ParseIP(trimmed)
		if ip == nil {
			return nil, nil, fmt.Errorf("无效的 SAN IP 地址: %q", trimmed)
		}
		addIP(ip)
	}
	return dnsNames, ipAddresses, nil
}

func contains(arr []string, s string) bool {
	for _, a := range arr {
		if a == s {
			return true
		}
	}
	return false
}
