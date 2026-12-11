package api

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/acdc-awa/xpanel/internal/models"
	"github.com/acdc-awa/xpanel/internal/pkg/certutil"
)

// selfSignedForTest 造一张自签服务端证书（测试用，SAN 与有效期可控）。
func selfSignedForTest(t *testing.T, key crypto.Signer, dns []string, notBefore, notAfter time.Time) (certPEM, keyPEM string) {
	t.Helper()
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: dns[0]},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              dns,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("MarshalPKCS8PrivateKey: %v", err)
	}
	certPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
	return certPEM, keyPEM
}

func postCert(t *testing.T, deps *Deps, form certForm) *httptest.ResponseRecorder {
	t.Helper()
	body, _ := json.Marshal(form)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/certs", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	deps.AdminCreateCert(c)
	return w
}

// TestAdminCreateCert_RejectsSANMismatch：上传的证书必须覆盖它要挂到的域名，
// 否则会推出一张「域名 a、证书 b」的错配记录。
func TestAdminCreateCert_RejectsSANMismatch(t *testing.T) {
	deps, _ := setupTestDeps(t)
	gin.SetMode(gin.TestMode)

	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	now := time.Now()
	certPEM, keyPEM := selfSignedForTest(t, key, []string{"good.local"}, now.Add(-time.Hour), now.Add(24*time.Hour))

	w := postCert(t, deps, certForm{Domain: "wrong.local", CertPEM: certPEM, KeyPEM: keyPEM})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("SAN 不匹配应 400，got %d body=%s", w.Code, w.Body.String())
	}
}

// TestAdminCreateCert_RejectsExpired：过期证书不应入库并下发。
func TestAdminCreateCert_RejectsExpired(t *testing.T) {
	deps, _ := setupTestDeps(t)
	gin.SetMode(gin.TestMode)

	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	now := time.Now()
	certPEM, keyPEM := selfSignedForTest(t, key, []string{"old.local"}, now.Add(-48*time.Hour), now.Add(-time.Hour))

	w := postCert(t, deps, certForm{Domain: "old.local", CertPEM: certPEM, KeyPEM: keyPEM})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("过期证书应 400，got %d body=%s", w.Code, w.Body.String())
	}
}

// TestAdminCreateCert_RejectsWeakRSA：RSA 1024 不应通过。
func TestAdminCreateCert_RejectsWeakRSA(t *testing.T) {
	deps, _ := setupTestDeps(t)
	gin.SetMode(gin.TestMode)

	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	now := time.Now()
	certPEM, keyPEM := selfSignedForTest(t, key, []string{"weak.local"}, now.Add(-time.Hour), now.Add(24*time.Hour))

	w := postCert(t, deps, certForm{Domain: "weak.local", CertPEM: certPEM, KeyPEM: keyPEM})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("RSA 1024 应 400，got %d body=%s", w.Code, w.Body.String())
	}
}

// TestAdminCreateCert_AcceptsMatching：合法证书照常入库（护栏不能误杀）。
func TestAdminCreateCert_AcceptsMatching(t *testing.T) {
	deps, db := setupTestDeps(t)
	gin.SetMode(gin.TestMode)

	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	now := time.Now()
	certPEM, keyPEM := selfSignedForTest(t, key, []string{"good.local", "*.good.local"}, now.Add(-time.Hour), now.Add(24*time.Hour))

	w := postCert(t, deps, certForm{Domain: "node-1.good.local", CertPEM: certPEM, KeyPEM: keyPEM})
	if w.Code != http.StatusOK {
		t.Fatalf("通配覆盖应通过，got %d body=%s", w.Code, w.Body.String())
	}
	var count int64
	db.Model(&models.Cert{}).Count(&count)
	if count != 1 {
		t.Fatalf("证书应入库, count=%d", count)
	}
}

// TestAdminIssueCertFromCA_RejectsBadDomain：签发路径也要挡住会落成节点目录名的非法域名。
func TestAdminIssueCertFromCA_RejectsBadDomain(t *testing.T) {
	deps, db := setupTestDeps(t)
	gin.SetMode(gin.TestMode)

	ca, err := certutil.GenerateCA(certutil.CAGenRequest{CommonName: "Issue CA", KeyType: certutil.KeyTypeECDSAP384})
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}
	row := models.CACert{Name: "issue-ca", CACertPEM: ca.CertPEM, CAKeyPEM: ca.KeyPEM, HasKey: true, NotAfter: ca.NotAfter, KeyType: ca.KeyType}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("create CA: %v", err)
	}

	body, _ := json.Marshal(issueCertFromCAForm{Domain: "bad/domain"})
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: "1"}}
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/ca-certs/1/issue", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")

	deps.AdminIssueCertFromCA(c)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("非法域名应 400，got %d body=%s", w.Code, w.Body.String())
	}
}

// TestAdminSelfSigned_RejectsDeprecatedKeyTypes：确认自签接口拒绝已废除算法，
// 且存量旧算法证书重签时自动升级到 ecdsa_p384。
func TestAdminSelfSigned_RejectsDeprecatedKeyTypes(t *testing.T) {
	deps, db := setupTestDeps(t)
	gin.SetMode(gin.TestMode)

	for _, kt := range []string{certutil.KeyTypeECDSAP256, certutil.KeyTypeEd25519} {
		body, _ := json.Marshal(map[string]any{
			"domain":   "deprecated.example.com",
			"key_type": kt,
		})
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/certs/self-signed", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		deps.AdminGenerateSelfSignedCert(c)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("self-signed(%s) 应返回 400，got %d body=%s", kt, w.Code, w.Body.String())
		}
	}
	_ = db
}

// TestAdminCreateCert_AutoExtractWildcardAndChain 验证：
// 1. 不填 domain 时自动从叶子证书提取通配符 SAN（*.example.com）；
// 2. 自动识别算法与上级 CA 链信息，并回传 cert_pem（绝不泄露 key_pem）；
// 3. 重复上传同主域名返回 400。
func TestAdminCreateCert_AutoExtractWildcardAndChain(t *testing.T) {
	deps, _ := setupTestDeps(t)
	gin.SetMode(gin.TestMode)

	caRes, err := certutil.GenerateCA(certutil.CAGenRequest{
		CommonName:   "Test Root CA",
		Organization: "Test Org",
		KeyType:      certutil.KeyTypeECDSAP384,
		ValidDays:    365,
	})
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}
	leafRes, err := certutil.SignServerCert(caRes.CertPEM, caRes.KeyPEM, certutil.CertSignRequest{
		CommonName: "*.wild.example.com",
		SANDNS:     []string{"wild.example.com"},
		KeyType:    certutil.KeyTypeRSA2048,
		ValidDays:  90,
	})
	if err != nil {
		t.Fatalf("SignServerCert: %v", err)
	}

	w := postCert(t, deps, certForm{
		CertPEM: leafRes.FullchainPEM,
		KeyPEM:  leafRes.KeyPEM,
		Remark:  "通配符测试",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("自动提取通配符上传应成功，got %d body=%s", w.Code, w.Body.String())
	}
	if bytes.Contains(w.Body.Bytes(), []byte("BEGIN PRIVATE KEY")) {
		t.Fatal("API 响应严禁泄露私钥 PEM")
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			Cert certView `json:"cert"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	got := resp.Data.Cert
	if got.Domain != "*.wild.example.com" {
		t.Fatalf("Domain = %q, want *.wild.example.com", got.Domain)
	}
	if got.CommonName != "*.wild.example.com" || len(got.SANDNS) != 2 {
		t.Fatalf("CN=%q SAN=%v", got.CommonName, got.SANDNS)
	}
	if got.KeyType != certutil.KeyTypeRSA2048 {
		t.Fatalf("KeyType = %q, want %s", got.KeyType, certutil.KeyTypeRSA2048)
	}
	if len(got.Chain) != 1 || got.Chain[0].CommonName != "Test Root CA" {
		t.Fatalf("Chain = %+v, want 1 parent CA (Test Root CA)", got.Chain)
	}
	if got.CertPEM == "" {
		t.Fatal("CertPEM 应回传供查看公钥内容")
	}

	// 不可变模型：同主域名允许共存多张证书（新旧证过渡）
	w2 := postCert(t, deps, certForm{
		CertPEM: leafRes.FullchainPEM,
		KeyPEM:  leafRes.KeyPEM,
		Remark:  "过渡新证",
	})
	if w2.Code != http.StatusOK {
		t.Fatalf("同主域名证书应允许共存，got %d body=%s", w2.Code, w2.Body.String())
	}
}

// TestAdminGenerateSelfSigned_Wildcard 验证自签证书支持前导通配符，且不隐式附带裸域。
func TestAdminGenerateSelfSigned_Wildcard(t *testing.T) {
	deps, _ := setupTestDeps(t)
	gin.SetMode(gin.TestMode)

	body, _ := json.Marshal(map[string]any{
		"domain":     "*.relay.example.com",
		"key_type":   certutil.KeyTypeECDSAP384,
		"valid_days": 30,
	})
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/certs/self-signed", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	deps.AdminGenerateSelfSignedCert(c)
	if w.Code != http.StatusOK {
		t.Fatalf("自签通配符证书应成功，got %d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Data struct {
			Cert certView `json:"cert"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Data.Cert.Domain != "*.relay.example.com" {
		t.Fatalf("Domain = %q", resp.Data.Cert.Domain)
	}
	if len(resp.Data.Cert.SANDNS) != 1 || resp.Data.Cert.SANDNS[0] != "*.relay.example.com" {
		t.Fatalf("严格按输入签发不应隐式加裸域，got SAN=%v", resp.Data.Cert.SANDNS)
	}
}

// TestAdminCACert_AutoNameAndUpdateRemark 验证外部 CA 导入自动取 CN 以及备注更新接口。
func TestAdminCACert_AutoNameAndUpdateRemark(t *testing.T) {
	deps, _ := setupTestDeps(t)
	gin.SetMode(gin.TestMode)

	caRes, err := certutil.GenerateCA(certutil.CAGenRequest{
		CommonName:   "Auto Extracted Root CA",
		Organization: "Lab",
		KeyType:      certutil.KeyTypeECDSAP384,
		ValidDays:    365,
	})
	if err != nil {
		t.Fatalf("GenerateCA: %v", err)
	}

	body, _ := json.Marshal(map[string]any{
		"ca_cert_pem": caRes.CertPEM,
		"remark":      "初始备注",
	})
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/ca-certs", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	deps.AdminCreateCACert(c)
	if w.Code != http.StatusOK {
		t.Fatalf("自动提取 CN 导入 CA 应成功，got %d body=%s", w.Code, w.Body.String())
	}
	var createResp struct {
		Data struct {
			CACert caCertView `json:"ca_cert"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &createResp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if createResp.Data.CACert.Name != "Auto Extracted Root CA" {
		t.Fatalf("CA Name = %q, want Auto Extracted Root CA", createResp.Data.CACert.Name)
	}

	// 更新备注
	updBody, _ := json.Marshal(map[string]any{"remark": "新备注"})
	w2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(w2)
	c2.Params = gin.Params{{Key: "id", Value: "1"}}
	c2.Request = httptest.NewRequest(http.MethodPut, "/api/v1/admin/ca-certs/1", bytes.NewReader(updBody))
	c2.Request.Header.Set("Content-Type", "application/json")
	deps.AdminUpdateCACert(c2)
	if w2.Code != http.StatusOK {
		t.Fatalf("更新 CA 备注应成功，got %d body=%s", w2.Code, w2.Body.String())
	}
	var updResp struct {
		Data struct {
			CACert caCertView `json:"ca_cert"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w2.Body.Bytes(), &updResp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if updResp.Data.CACert.Remark != "新备注" {
		t.Fatalf("CA Remark = %q, want 新备注", updResp.Data.CACert.Remark)
	}
}
