package cert_deploy

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/0xJacky/Nginx-UI/api/certificate"
	"github.com/0xJacky/Nginx-UI/internal/cache"
	"github.com/0xJacky/Nginx-UI/internal/cert/deploy"
	internalmcp "github.com/0xJacky/Nginx-UI/internal/mcp"
	"github.com/0xJacky/Nginx-UI/internal/plugin"
	internaluser "github.com/0xJacky/Nginx-UI/internal/user"
	"github.com/0xJacky/Nginx-UI/model"
	"github.com/0xJacky/Nginx-UI/query"
	"github.com/0xJacky/Nginx-UI/settings"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uozi-tech/cosy"
	cosyModel "github.com/uozi-tech/cosy/model"
	"gorm.io/driver/sqlite"
)

const (
	apiTestKind = "plugin:api-cdn"
	// altTestKind is a second served kind a modify may switch to.
	altTestKind = "plugin:api-cdn-alt"
)

// apiSource serves the API test kinds and remembers the pushes.
type apiSource struct {
	mu sync.Mutex
	// kinds replaces the default kinds while a test simulates a plugin
	// update; nil serves the default form.
	kinds              []deploy.TargetKind
	validated          int
	pushes             []bool
	lastConfig         map[string]string
	lastCert           *deploy.CertificateContext
	lastValidateLocale string
	lastPushLocale     string
}

// defaultAPITestKinds is the form the API tests start from.
func defaultAPITestKinds() []deploy.TargetKind {
	return []deploy.TargetKind{
		{Kind: apiTestKind, Name: "API CDN", PluginID: "io.github.example.cdn", Fields: []deploy.KindField{
			{Key: "zone_id", DisplayName: "Zone ID", Required: true},
			{Key: "cdn_domain", DisplayName: "CDN domain"},
			{Key: "api_token", DisplayName: "API token", Secret: true},
		}},
		{Kind: altTestKind, Name: "API CDN Alt", PluginID: "io.github.example.cdn", Fields: []deploy.KindField{
			{Key: "zone_id", DisplayName: "Zone ID", Required: true},
			{Key: "api_token", DisplayName: "API token", Secret: true},
		}},
	}
}

func (s *apiSource) Kinds() []deploy.TargetKind {
	s.mu.Lock()
	defer s.mu.Unlock()
	kinds := s.kinds
	if kinds == nil {
		kinds = defaultAPITestKinds()
	}
	return append([]deploy.TargetKind(nil), kinds...)
}

// setKinds overrides the offered kinds, nil restores the default form.
func (s *apiSource) setKinds(kinds []deploy.TargetKind) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kinds = kinds
}

func (s *apiSource) Validate(ctx context.Context, _ string, config map[string]string, cert *deploy.CertificateContext) error {
	s.mu.Lock()
	s.validated++
	s.lastCert = cert
	s.lastValidateLocale = deploy.LocaleFromContext(ctx)
	s.mu.Unlock()
	if config["zone_id"] == "missing" {
		return cosy.WrapErrorWithParams(plugin.ErrDeployConfigInvalid, "zone_id", "no such zone")
	}
	if domain := config["cdn_domain"]; domain != "" && cert != nil && !slices.Contains(cert.Domains, domain) {
		return cosy.WrapErrorWithParams(plugin.ErrDeployConfigInvalid, "cdn_domain",
			"the certificate does not cover it")
	}
	return nil
}

func (s *apiSource) Push(ctx context.Context, _ string, config map[string]string, cert deploy.Certificate, dryRun bool) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pushes = append(s.pushes, dryRun)
	s.lastPushLocale = deploy.LocaleFromContext(ctx)
	s.lastConfig = make(map[string]string, len(config))
	for key, value := range config {
		s.lastConfig[key] = value
	}
	if config["zone_id"] == "down" {
		return "", errors.New("cdn is down")
	}
	if dryRun {
		return "would push " + cert.Name, nil
	}
	return "pushed " + cert.Name, nil
}

func (s *apiSource) validations() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.validated
}

func (s *apiSource) pushedConfig() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastConfig
}

func (s *apiSource) lastCertificate() *deploy.CertificateContext {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastCert
}

func (s *apiSource) validateLocale() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastValidateLocale
}

func (s *apiSource) pushLocale() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastPushLocale
}

var registerAPISource = sync.OnceValue(func() *apiSource {
	source := &apiSource{}
	deploy.RegisterSource(source)
	return source
})

func setupDB(t *testing.T) {
	t.Helper()
	cache.InitInMemoryCache()
	t.Cleanup(cache.Shutdown)

	cosyModel.ClearCollection()
	cosy.RegisterModels(model.User{}, model.Passkey{}, model.Cert{}, model.CertDeployTarget{}, model.CertDeployment{}, model.CertDeployReveal{})
	db := cosy.InitDB(sqlite.Open(filepath.Join(t.TempDir(), "cert-deploy.db")))
	model.Use(db)
	t.Cleanup(func() { model.Use(nil) })
	query.SetDefault(db)
}

// createCert stores a certificate whose files nginx could serve.
func createCert(t *testing.T, name string) *model.Cert {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: name},
		DNSNames:     []string{name},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)

	dir := t.TempDir()
	certPath := filepath.Join(dir, "fullchain.cer")
	keyPath := filepath.Join(dir, "private.key")
	require.NoError(t, os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600))
	require.NoError(t, os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600))

	certModel := &model.Cert{Name: name, SSLCertificatePath: certPath, SSLCertificateKeyPath: keyPath}
	require.NoError(t, query.Cert.Create(certModel))
	return certModel
}

func newRouter(serviceToken *internalmcp.ServiceTokenPrincipal, user *model.User) *gin.Engine {
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if serviceToken != nil {
			c.Set(internalmcp.ServiceTokenPrincipalKey, serviceToken)
		}
		if user != nil {
			c.Set("user", user)
		}
		c.Next()
	})
	g := router.Group("/")
	// Registered next to the certificate routes, as in the real router, so
	// a conflicting path panics here.
	certificate.InitCertificateRouter(g)
	InitRouter(g)
	return router
}

func request(router http.Handler, method, path, body, session string) *httptest.ResponseRecorder {
	return requestWithLocale(router, method, path, body, session, "")
}

func requestWithLocale(router http.Handler, method, path, body, session, locale string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	if session != "" {
		req.Header.Set("X-Secure-Session-ID", session)
	}
	if locale != "" {
		req.Header.Set("X-Locale", locale)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	return recorder
}

func TestTargetsAreValidatedAndStoredEncrypted(t *testing.T) {
	gin.SetMode(gin.TestMode)
	source := registerAPISource()
	setupDB(t)
	certModel := createCert(t, "example.com")

	admin := &model.User{Model: model.Model{ID: 201}, Name: "admin", Status: true, OTPSecret: []byte("enabled")}
	require.NoError(t, model.UseDB().Create(admin).Error)
	session := internaluser.SetSecureSessionID(admin.ID)
	router := newRouter(nil, admin)

	recorder := request(router, http.MethodGet, "/cert_deploy_targets/kinds", "", "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), apiTestKind)

	// A required field left empty is rejected before the plugin is asked.
	before := source.validations()
	recorder = request(router, http.MethodPost, "/cert_deploy_targets",
		`{"name":"cdn","kind":"`+apiTestKind+`","config":{"api_token":"t"},"enabled":true}`, session)
	require.NotEqual(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), `"code":55204`)
	require.Equal(t, before, source.validations())

	// The plugin rejects a value.
	recorder = request(router, http.MethodPost, "/cert_deploy_targets",
		`{"name":"cdn","kind":"`+apiTestKind+`","config":{"zone_id":"missing"},"enabled":true}`, session)
	require.Contains(t, recorder.Body.String(), `"code":55204`)

	// A kind nobody serves and a certificate that does not exist are refused.
	recorder = request(router, http.MethodPost, "/cert_deploy_targets",
		`{"name":"cdn","kind":"plugin:gone","config":{"zone_id":"z"},"enabled":true}`, session)
	require.Contains(t, recorder.Body.String(), `"code":55203`)
	recorder = request(router, http.MethodPost, "/cert_deploy_targets",
		`{"name":"cdn","kind":"`+apiTestKind+`","config":{"zone_id":"z"},"cert_id":999,"enabled":true}`, session)
	require.NotEqual(t, http.StatusOK, recorder.Code, recorder.Body.String())
	count, err := query.CertDeployTarget.Count()
	require.NoError(t, err)
	require.Zero(t, count)

	recorder = request(router, http.MethodPost, "/cert_deploy_targets",
		`{"name":"cdn","kind":"`+apiTestKind+`","config":{"zone_id":"z","api_token":"secret-token"},"cert_id":`+
			strconv.FormatUint(certModel.ID, 10)+`,"enabled":true}`, session)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var created model.CertDeployTarget
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &created))
	require.True(t, created.Enabled)

	var raw string
	require.NoError(t, model.UseDB().Raw("SELECT config FROM cert_deploy_targets WHERE id = ?", created.ID).Scan(&raw).Error)
	require.NotContains(t, raw, "secret-token", "the configuration is encrypted at rest")

	// Toggling the switch is not validated again; a disabled target stays so.
	validated := source.validations()
	path := "/cert_deploy_targets/" + strconv.FormatUint(created.ID, 10)
	recorder = request(router, http.MethodPost, path, `{"enabled":false}`, session)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Equal(t, validated, source.validations())
	stored, err := query.CertDeployTarget.Where(query.CertDeployTarget.ID.Eq(created.ID)).First()
	require.NoError(t, err)
	require.False(t, stored.Enabled)
	require.Equal(t, "secret-token", stored.Config["api_token"])

	// Changes need a secure session.
	recorder = request(router, http.MethodPost, path, `{"enabled":true}`, "")
	require.NotEqual(t, http.StatusOK, recorder.Code)

	// An MCP service token reads targets without their values.
	tokenRouter := newRouter(&internalmcp.ServiceTokenPrincipal{PublicID: "t", Scopes: []string{"read"}}, nil)
	for _, readPath := range []string{"/cert_deploy_targets", path} {
		recorder = request(tokenRouter, http.MethodGet, readPath, "", "")
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		require.NotContains(t, recorder.Body.String(), "secret-token")
		require.NotContains(t, recorder.Body.String(), `"config"`)
	}
}

// TestTargetCertificateCoverage covers the save and test checks against the
// domains the bound certificate covers.
func TestTargetCertificateCoverage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	source := registerAPISource()
	setupDB(t)

	covered := createCert(t, "example.com")
	other := createCert(t, "other.org")
	coveredID := strconv.FormatUint(covered.ID, 10)
	otherID := strconv.FormatUint(other.ID, 10)

	admin := &model.User{Model: model.Model{ID: 205}, Name: "admin", Status: true, OTPSecret: []byte("enabled")}
	require.NoError(t, model.UseDB().Create(admin).Error)
	session := internaluser.SetSecureSessionID(admin.ID)
	router := newRouter(nil, admin)

	// A configuration the bound certificate does not cover is refused, and
	// nothing is stored.
	recorder := request(router, http.MethodPost, "/cert_deploy_targets",
		`{"name":"cdn","kind":"`+apiTestKind+`","config":{"zone_id":"z","cdn_domain":"outside.example"},"cert_id":`+coveredID+`,"enabled":true}`, session)
	require.Contains(t, recorder.Body.String(), `"code":55204`)
	require.Contains(t, recorder.Body.String(), "cdn_domain")
	count, err := query.CertDeployTarget.Count()
	require.NoError(t, err)
	require.Zero(t, count)

	// A covered configuration is stored.
	recorder = request(router, http.MethodPost, "/cert_deploy_targets",
		`{"name":"cdn","kind":"`+apiTestKind+`","config":{"zone_id":"z","cdn_domain":"example.com"},"cert_id":`+coveredID+`,"enabled":true}`, session)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.NotNil(t, source.lastCertificate(), "a bound target validates against its certificate")
	assert.Contains(t, source.lastCertificate().Domains, "example.com")
	var target model.CertDeployTarget
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &target))
	path := "/cert_deploy_targets/" + strconv.FormatUint(target.ID, 10)

	// Rebinding to a certificate that does not cover the configured domain is
	// checked even though only cert_id changed.
	validated := source.validations()
	recorder = request(router, http.MethodPost, path, `{"cert_id":`+otherID+`}`, session)
	require.Contains(t, recorder.Body.String(), `"code":55204`)
	require.Contains(t, recorder.Body.String(), "cdn_domain")
	require.Equal(t, validated+1, source.validations())

	// Unbinding to all certificates checks the configuration without a
	// certificate, so the plugin still runs.
	validated = source.validations()
	recorder = request(router, http.MethodPost, path, `{"cert_id":0}`, session)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Equal(t, validated+1, source.validations())
	require.Nil(t, source.lastCertificate(), "an all-certificate target validates without one")
	stored, err := query.CertDeployTarget.Where(query.CertDeployTarget.ID.Eq(target.ID)).First()
	require.NoError(t, err)
	require.Zero(t, stored.CertID)

	// A kind no source serves keeps accepting a rebind while its plugin is
	// disabled.
	gone := &model.CertDeployTarget{Name: "gone", Kind: "plugin:gone", Config: map[string]string{"zone_id": "z"}, CertID: covered.ID}
	require.NoError(t, query.CertDeployTarget.Create(gone))
	recorder = request(router, http.MethodPost, "/cert_deploy_targets/"+strconv.FormatUint(gone.ID, 10),
		`{"cert_id":`+otherID+`}`, session)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

	// A certificate file that cannot be read does not block the save; the
	// check falls back to the configuration alone.
	missing := &model.Cert{Name: "missing", SSLCertificatePath: filepath.Join(t.TempDir(), "missing.cer")}
	require.NoError(t, query.Cert.Create(missing))
	recorder = request(router, http.MethodPost, "/cert_deploy_targets",
		`{"name":"missing-file","kind":"`+apiTestKind+`","config":{"zone_id":"z","cdn_domain":"outside.example"},"cert_id":`+
			strconv.FormatUint(missing.ID, 10)+`,"enabled":true}`, session)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

	// Testing checks the chosen certificate too.
	recorder = request(router, http.MethodPost, "/cert_deploy_targets/test",
		`{"kind":"`+apiTestKind+`","config":{"zone_id":"z","cdn_domain":"other.org"},"cert_id":`+coveredID+`}`, session)
	require.Contains(t, recorder.Body.String(), `"code":55204`)
	require.Contains(t, recorder.Body.String(), "cdn_domain")
	recorder = request(router, http.MethodPost, "/cert_deploy_targets/test",
		`{"kind":"`+apiTestKind+`","config":{"zone_id":"z","cdn_domain":"example.com"},"cert_id":`+coveredID+`}`, session)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), "would push example.com")
}

func TestDeployEndpoints(t *testing.T) {
	gin.SetMode(gin.TestMode)
	source := registerAPISource()
	setupDB(t)
	certModel := createCert(t, "example.com")
	certID := strconv.FormatUint(certModel.ID, 10)

	up := &model.CertDeployTarget{Name: "up", Kind: apiTestKind, Config: map[string]string{"zone_id": "z"}, Enabled: true}
	down := &model.CertDeployTarget{Name: "down", Kind: apiTestKind, Config: map[string]string{"zone_id": "down"}, CertID: certModel.ID, Enabled: true}
	require.NoError(t, query.CertDeployTarget.Create(up, down))

	admin := &model.User{Model: model.Model{ID: 202}, Name: "admin", Status: true, OTPSecret: []byte("enabled")}
	require.NoError(t, model.UseDB().Create(admin).Error)
	session := internaluser.SetSecureSessionID(admin.ID)
	router := newRouter(nil, admin)

	// Pushing needs a secure session.
	recorder := request(router, http.MethodPost, "/certs/"+certID+"/deploy", "", "")
	require.NotEqual(t, http.StatusOK, recorder.Code)

	recorder = request(router, http.MethodPost, "/certs/"+certID+"/deploy", "", session)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var results struct {
		Data []deploy.Result `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &results))
	require.Len(t, results.Data, 2)
	assert.Equal(t, model.CertDeploymentOK, results.Data[0].Status)
	assert.Equal(t, "pushed example.com", results.Data[0].Message)
	assert.Equal(t, model.CertDeploymentFailed, results.Data[1].Status)
	assert.Contains(t, results.Data[1].Message, "cdn is down")

	recorder = request(router, http.MethodGet, "/certs/"+certID+"/deploy_targets", "", "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var targets struct {
		Data []certificateTarget `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &targets))
	require.Len(t, targets.Data, 2)
	assert.Equal(t, "API CDN", targets.Data[0].KindName)
	require.NotNil(t, targets.Data[1].Last)
	assert.Equal(t, model.CertDeploymentFailed, targets.Data[1].Last.Status)
	assert.NotContains(t, recorder.Body.String(), `"config"`)

	recorder = request(router, http.MethodPost, "/cert_deploy_targets/"+strconv.FormatUint(up.ID, 10)+"/deploy", "", session)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	recorder = request(router, http.MethodGet, "/cert_deploy_targets/"+strconv.FormatUint(up.ID, 10)+"/deployments", "", "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var deployments struct {
		Data []model.CertDeployment `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &deployments))
	require.Len(t, deployments.Data, 2)

	// A dry run tests a configuration and records nothing.
	pushes := len(source.pushes)
	recorder = request(router, http.MethodPost, "/cert_deploy_targets/test",
		`{"kind":"`+apiTestKind+`","config":{"zone_id":"z"},"cert_id":`+certID+`}`, session)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), "would push example.com")
	require.True(t, source.pushes[pushes])
	recorder = request(router, http.MethodPost, "/cert_deploy_targets/test",
		`{"kind":"`+apiTestKind+`","config":{}}`, session)
	require.Contains(t, recorder.Body.String(), `"code":55204`)
	count, err := query.CertDeployment.Count()
	require.NoError(t, err)
	require.Equal(t, int64(3), count)
}

// TestRequestLocaleReachesTheDeploySource covers the interface language the
// host forwards to plugins: the X-Locale header when it names a catalog
// language, otherwise the language of the signed in user.
func TestRequestLocaleReachesTheDeploySource(t *testing.T) {
	gin.SetMode(gin.TestMode)
	source := registerAPISource()
	setupDB(t)
	certModel := createCert(t, "example.com")
	certID := strconv.FormatUint(certModel.ID, 10)

	admin := &model.User{Model: model.Model{ID: 208}, Name: "admin", Status: true, OTPSecret: []byte("enabled"), Language: "zh_TW"}
	require.NoError(t, model.UseDB().Create(admin).Error)
	session := internaluser.SetSecureSessionID(admin.ID)
	router := newRouter(nil, admin)

	// A save validates with the language of the requesting page.
	recorder := requestWithLocale(router, http.MethodPost, "/cert_deploy_targets",
		`{"name":"cdn","kind":"`+apiTestKind+`","config":{"zone_id":"z"},"enabled":true}`, session, "zh_CN")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, "zh_CN", source.validateLocale())
	var target model.CertDeployTarget
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &target))

	// A test validates and dry-runs with it too.
	recorder = requestWithLocale(router, http.MethodPost, "/cert_deploy_targets/test",
		`{"kind":"`+apiTestKind+`","config":{"zone_id":"z"},"cert_id":`+certID+`}`, session, "zh_CN")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, "zh_CN", source.validateLocale())
	assert.Equal(t, "zh_CN", source.pushLocale())

	// An unknown header falls back to the user's language.
	recorder = requestWithLocale(router, http.MethodPost, "/cert_deploy_targets/test",
		`{"kind":"`+apiTestKind+`","config":{"zone_id":"z"},"cert_id":`+certID+`}`, session, "xx_YY")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, "zh_TW", source.validateLocale())
	assert.Equal(t, "zh_TW", source.pushLocale())

	// Without the header the user's language is used.
	recorder = request(router, http.MethodPost, "/cert_deploy_targets/test",
		`{"kind":"`+apiTestKind+`","config":{"zone_id":"z"},"cert_id":`+certID+`}`, session)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, "zh_TW", source.validateLocale())
	assert.Equal(t, "zh_TW", source.pushLocale())

	// A push on demand carries the language too, through both endpoints.
	recorder = requestWithLocale(router, http.MethodPost, "/certs/"+certID+"/deploy", "", session, "zh_CN")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, "zh_CN", source.pushLocale())
	recorder = requestWithLocale(router, http.MethodPost, "/cert_deploy_targets/"+strconv.FormatUint(target.ID, 10)+"/deploy", "", session, "fr_FR")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, "fr_FR", source.pushLocale())

	// A user without a usable language leaves the locale empty, and the
	// request still succeeds.
	plain := &model.User{Model: model.Model{ID: 209}, Name: "plain", Status: true, OTPSecret: []byte("enabled"), Language: "not-a-language"}
	require.NoError(t, model.UseDB().Create(plain).Error)
	plainRouter := newRouter(nil, plain)
	recorder = request(plainRouter, http.MethodPost, "/cert_deploy_targets/test",
		`{"kind":"`+apiTestKind+`","config":{"zone_id":"z"},"cert_id":`+certID+`}`, internaluser.SetSecureSessionID(plain.ID))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Empty(t, source.validateLocale())
	assert.Empty(t, source.pushLocale())
}

// TestTargetCredentialsAreRedacted covers the interactive reads and writes
// that used to return the stored credentials in full.
func TestTargetCredentialsAreRedacted(t *testing.T) {
	gin.SetMode(gin.TestMode)
	registerAPISource()
	setupDB(t)

	admin := &model.User{Model: model.Model{ID: 203}, Name: "admin", Status: true, OTPSecret: []byte("enabled")}
	require.NoError(t, model.UseDB().Create(admin).Error)
	session := internaluser.SetSecureSessionID(admin.ID)
	router := newRouter(nil, admin)

	recorder := request(router, http.MethodPost, "/cert_deploy_targets",
		`{"name":"cdn","kind":"`+apiTestKind+`","config":{"zone_id":"z","api_token":"stored-token"},"enabled":true}`, session)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), settings.RedactedSensitiveValue)
	require.NotContains(t, recorder.Body.String(), "stored-token")
	require.Contains(t, recorder.Body.String(), `"zone_id":"z"`)

	var created model.CertDeployTarget
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &created))
	require.Equal(t, settings.RedactedSensitiveValue, created.Config["api_token"])
	path := "/cert_deploy_targets/" + strconv.FormatUint(created.ID, 10)

	for _, readPath := range []string{"/cert_deploy_targets", path} {
		recorder = request(router, http.MethodGet, readPath, "", "")
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		require.Contains(t, recorder.Body.String(), settings.RedactedSensitiveValue)
		require.NotContains(t, recorder.Body.String(), "stored-token")
		require.Contains(t, recorder.Body.String(), `"zone_id":"z"`)
	}

	// The placeholder of a redacted read keeps the stored credential when it
	// is echoed back with every other value unchanged.
	recorder = request(router, http.MethodPost, path,
		`{"config":{"zone_id":"z","api_token":"`+settings.RedactedSensitiveValue+`"}}`, session)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.NotContains(t, recorder.Body.String(), "stored-token")
	require.Contains(t, recorder.Body.String(), settings.RedactedSensitiveValue)
	stored, err := query.CertDeployTarget.Where(query.CertDeployTarget.ID.Eq(created.ID)).First()
	require.NoError(t, err)
	require.Equal(t, "stored-token", stored.Config["api_token"])

	// Changing another value while echoing the placeholder is refused, and
	// nothing is written.
	recorder = request(router, http.MethodPost, path,
		`{"config":{"zone_id":"changed","api_token":"`+settings.RedactedSensitiveValue+`"}}`, session)
	require.Contains(t, recorder.Body.String(), `"code":55204`)
	require.Contains(t, recorder.Body.String(), "enter it again")
	stored, err = query.CertDeployTarget.Where(query.CertDeployTarget.ID.Eq(created.ID)).First()
	require.NoError(t, err)
	require.Equal(t, "z", stored.Config["zone_id"])
	require.Equal(t, "stored-token", stored.Config["api_token"])

	// A create has no stored value the placeholder could stand for.
	recorder = request(router, http.MethodPost, "/cert_deploy_targets",
		`{"name":"second","kind":"`+apiTestKind+`","config":{"zone_id":"z","api_token":"`+settings.RedactedSensitiveValue+`"},"enabled":true}`, session)
	require.Contains(t, recorder.Body.String(), `"code":55204`)
	require.Contains(t, recorder.Body.String(), "reserved")
	count, err := query.CertDeployTarget.Count()
	require.NoError(t, err)
	require.Equal(t, int64(1), count)

	// A stored kind the sources no longer offer, a key the current schema no
	// longer declares and a row saved before fingerprints existed all fail
	// closed.
	gone := &model.CertDeployTarget{Name: "gone", Kind: "plugin:gone", Config: map[string]string{"api_secret": "gone-secret", "empty": ""}}
	legacy := &model.CertDeployTarget{Name: "legacy", Kind: apiTestKind, Config: map[string]string{
		"zone_id": "z", "api_token": "legacy-token", "old_field": "old-secret",
	}}
	require.NoError(t, query.CertDeployTarget.Create(gone, legacy))

	recorder = request(router, http.MethodGet, "/cert_deploy_targets/"+strconv.FormatUint(gone.ID, 10), "", "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.NotContains(t, recorder.Body.String(), "gone-secret")
	require.Contains(t, recorder.Body.String(), settings.RedactedSensitiveValue)
	require.Contains(t, recorder.Body.String(), `"empty":""`)

	recorder = request(router, http.MethodGet, "/cert_deploy_targets/"+strconv.FormatUint(legacy.ID, 10), "", "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.NotContains(t, recorder.Body.String(), "legacy-token")
	require.NotContains(t, recorder.Body.String(), "old-secret")
	require.Contains(t, recorder.Body.String(), settings.RedactedSensitiveValue)
	// A row saved before fingerprints existed hides every value, non-secret
	// ones included, until every value is entered again.
	require.Contains(t, recorder.Body.String(), `"zone_id":"`+settings.RedactedSensitiveValue+`"`)
}

// TestDryRunResolvesStoredTargetSecrets covers the dry run of a redacted form.
func TestDryRunResolvesStoredTargetSecrets(t *testing.T) {
	gin.SetMode(gin.TestMode)
	source := registerAPISource()
	setupDB(t)
	certModel := createCert(t, "example.com")
	certID := strconv.FormatUint(certModel.ID, 10)

	target := &model.CertDeployTarget{Name: "with-token", Kind: apiTestKind, Config: map[string]string{
		"zone_id": "z", "api_token": "stored-token",
	}, Enabled: true}
	require.NoError(t, query.CertDeployTarget.Create(target))
	targetID := strconv.FormatUint(target.ID, 10)

	admin := &model.User{Model: model.Model{ID: 204}, Name: "admin", Status: true, OTPSecret: []byte("enabled")}
	require.NoError(t, model.UseDB().Create(admin).Error)
	session := internaluser.SetSecureSessionID(admin.ID)
	router := newRouter(nil, admin)

	// A saved target plus an echoed placeholder resolves to the stored values.
	pushes := len(source.pushes)
	recorder := request(router, http.MethodPost, "/cert_deploy_targets/test",
		`{"kind":"`+apiTestKind+`","target_id":`+targetID+`,"config":{"zone_id":"z","api_token":"`+
			settings.RedactedSensitiveValue+`"},"cert_id":`+certID+`}`, session)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), "would push example.com")
	require.Equal(t, pushes+1, len(source.pushes))
	require.Equal(t, "stored-token", source.pushedConfig()["api_token"])

	// A saved target without a form value uses the stored configuration.
	pushes = len(source.pushes)
	recorder = request(router, http.MethodPost, "/cert_deploy_targets/test",
		`{"kind":"`+apiTestKind+`","target_id":`+targetID+`,"cert_id":`+certID+`}`, session)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Equal(t, pushes+1, len(source.pushes))
	require.Equal(t, "stored-token", source.pushedConfig()["api_token"])

	// Without a saved target a placeholder is reserved.
	pushes = len(source.pushes)
	recorder = request(router, http.MethodPost, "/cert_deploy_targets/test",
		`{"kind":"`+apiTestKind+`","config":{"api_token":"`+settings.RedactedSensitiveValue+`"}}`, session)
	require.Contains(t, recorder.Body.String(), `"code":55204`)
	require.Contains(t, recorder.Body.String(), "reserved")
	require.Equal(t, pushes, len(source.pushes))

	// A changed context refuses the placeholder instead of guessing.
	recorder = request(router, http.MethodPost, "/cert_deploy_targets/test",
		`{"kind":"`+apiTestKind+`","target_id":`+targetID+`,"config":{"zone_id":"changed","api_token":"`+
			settings.RedactedSensitiveValue+`"}}`, session)
	require.Contains(t, recorder.Body.String(), `"code":55204`)
	require.Equal(t, pushes, len(source.pushes))

	recorder = request(router, http.MethodPost, "/cert_deploy_targets/test",
		`{"kind":"plugin:other","target_id":`+targetID+`,"config":{"zone_id":"z","api_token":"`+
			settings.RedactedSensitiveValue+`"}}`, session)
	require.Contains(t, recorder.Body.String(), `"code":55204`)
	require.Equal(t, pushes, len(source.pushes))

	// A saved target without a form value must keep its kind.
	recorder = request(router, http.MethodPost, "/cert_deploy_targets/test",
		`{"kind":"plugin:other","target_id":`+targetID+`}`, session)
	require.Contains(t, recorder.Body.String(), `"code":55204`)
	require.Equal(t, pushes, len(source.pushes))
}

// TestKindChangeRequiresNewValues covers a modify that switches the kind
// without the values of the new kind: the stored configuration must not be
// checked against, or carried over to, the new kind.
func TestKindChangeRequiresNewValues(t *testing.T) {
	gin.SetMode(gin.TestMode)
	registerAPISource()
	setupDB(t)

	admin := &model.User{Model: model.Model{ID: 206}, Name: "admin", Status: true, OTPSecret: []byte("enabled")}
	require.NoError(t, model.UseDB().Create(admin).Error)
	session := internaluser.SetSecureSessionID(admin.ID)
	router := newRouter(nil, admin)

	const storedToken = "stored-credential"
	recorder := request(router, http.MethodPost, "/cert_deploy_targets",
		`{"name":"cdn","kind":"`+apiTestKind+`","config":{"zone_id":"z","api_token":"`+storedToken+`"},"enabled":true}`, session)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.NotContains(t, recorder.Body.String(), storedToken)
	var created model.CertDeployTarget
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &created))
	path := "/cert_deploy_targets/" + strconv.FormatUint(created.ID, 10)

	// A kind change alone or with a null configuration would hand the stored
	// values to the new kind and keep them, so both are refused.
	for _, body := range []string{
		`{"kind":"` + altTestKind + `"}`,
		`{"kind":"` + altTestKind + `","config":null}`,
	} {
		recorder = request(router, http.MethodPost, path, body, session)
		require.NotEqual(t, http.StatusOK, recorder.Code, recorder.Body.String())
		require.Contains(t, recorder.Body.String(), `"code":55204`)
		require.NotContains(t, recorder.Body.String(), storedToken)
		stored, err := query.CertDeployTarget.Where(query.CertDeployTarget.ID.Eq(created.ID)).First()
		require.NoError(t, err)
		require.Equal(t, apiTestKind, stored.Kind)
		require.Equal(t, map[string]string{"zone_id": "z", "api_token": storedToken}, stored.Config)
	}

	// With every value of the new kind the switch is stored.
	const newToken = "replacement-credential"
	recorder = request(router, http.MethodPost, path,
		`{"kind":"`+altTestKind+`","config":{"zone_id":"z2","api_token":"`+newToken+`"}}`, session)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.NotContains(t, recorder.Body.String(), newToken)
	require.Contains(t, recorder.Body.String(), `"kind":"`+altTestKind+`"`)
	stored, err := query.CertDeployTarget.Where(query.CertDeployTarget.ID.Eq(created.ID)).First()
	require.NoError(t, err)
	require.Equal(t, altTestKind, stored.Kind)
	require.Equal(t, map[string]string{"zone_id": "z2", "api_token": newToken}, stored.Config)
}

// TestTargetSchemaFingerprintRedactsOnFormChange covers a plugin update that
// changes the target form: a value that used to be readable must not become
// readable again just because a field stopped being declared secret.
func TestTargetSchemaFingerprintRedactsOnFormChange(t *testing.T) {
	gin.SetMode(gin.TestMode)
	source := registerAPISource()
	source.setKinds(nil)
	t.Cleanup(func() { source.setKinds(nil) })
	setupDB(t)

	// The test form adds an optional value so an empty stored value stays
	// visible through a full redaction.
	baseKinds := []deploy.TargetKind{
		{Kind: apiTestKind, Name: "API CDN", PluginID: "io.github.example.cdn", Fields: []deploy.KindField{
			{Key: "zone_id", DisplayName: "Zone ID", Required: true},
			{Key: "cdn_domain", DisplayName: "CDN domain"},
			{Key: "api_token", DisplayName: "API token", Secret: true},
			{Key: "cdn_region", DisplayName: "CDN region"},
		}},
	}
	driftedKinds := []deploy.TargetKind{
		{Kind: apiTestKind, Name: "API CDN", PluginID: "io.github.example.cdn", Fields: []deploy.KindField{
			{Key: "zone_id", DisplayName: "Zone ID", Required: true},
			{Key: "cdn_domain", DisplayName: "CDN domain", Secret: true},
			{Key: "api_token", DisplayName: "API token", Secret: true},
			{Key: "cdn_region", DisplayName: "CDN region"},
		}},
	}
	source.setKinds(baseKinds)
	baseSchema := deploy.ConfigSchemaFingerprint(apiTestKind)

	admin := &model.User{Model: model.Model{ID: 207}, Name: "admin", Status: true, OTPSecret: []byte("enabled")}
	require.NoError(t, model.UseDB().Create(admin).Error)
	session := internaluser.SetSecureSessionID(admin.ID)
	router := newRouter(nil, admin)

	recorder := request(router, http.MethodPost, "/cert_deploy_targets",
		`{"name":"cdn","kind":"`+apiTestKind+`","config":{"zone_id":"z","cdn_domain":"cdn.example.com","api_token":"stored-token","cdn_region":""},"enabled":true}`, session)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var created model.CertDeployTarget
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &created))
	path := "/cert_deploy_targets/" + strconv.FormatUint(created.ID, 10)

	stored, err := query.CertDeployTarget.Where(query.CertDeployTarget.ID.Eq(created.ID)).First()
	require.NoError(t, err)
	assert.Equal(t, baseSchema, stored.ConfigSchema,
		"a create records the form of the saved values")

	// While the form is unchanged, only the declared secret is hidden.
	view := func(targetPath string) model.CertDeployTarget {
		t.Helper()
		recorder := request(router, http.MethodGet, targetPath, "", "")
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		var target model.CertDeployTarget
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &target))
		return target
	}
	got := view(path)
	assert.Equal(t, "z", got.Config["zone_id"])
	assert.Equal(t, "cdn.example.com", got.Config["cdn_domain"])
	assert.Equal(t, settings.RedactedSensitiveValue, got.Config["api_token"])
	assert.Equal(t, "", got.Config["cdn_region"])

	// A plugin update that makes a non-secret field secret changes the form.
	source.setKinds(driftedKinds)
	driftedSchema := deploy.ConfigSchemaFingerprint(apiTestKind)
	got = view(path)
	assert.Equal(t, settings.RedactedSensitiveValue, got.Config["zone_id"])
	assert.Equal(t, settings.RedactedSensitiveValue, got.Config["cdn_domain"],
		"a formerly non-secret value hides too")
	assert.Equal(t, settings.RedactedSensitiveValue, got.Config["api_token"])
	assert.Equal(t, "", got.Config["cdn_region"], "empty values stay visible")

	// Echoing the placeholders cannot restore the stored values against a
	// changed form, and writes nothing.
	recorder = request(router, http.MethodPost, path,
		`{"config":{"zone_id":"`+settings.RedactedSensitiveValue+`","cdn_domain":"`+settings.RedactedSensitiveValue+`","api_token":"`+
			settings.RedactedSensitiveValue+`","cdn_region":""}}`, session)
	require.NotEqual(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), `"code":55204`)
	require.Contains(t, recorder.Body.String(), "form changed")
	stored, err = query.CertDeployTarget.Where(query.CertDeployTarget.ID.Eq(created.ID)).First()
	require.NoError(t, err)
	assert.Equal(t, baseSchema, stored.ConfigSchema)
	assert.Equal(t, "stored-token", stored.Config["api_token"])
	assert.Equal(t, "cdn.example.com", stored.Config["cdn_domain"])

	// An enabled-only change does not bless the changed form.
	recorder = request(router, http.MethodPost, path, `{"enabled":false}`, session)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	stored, err = query.CertDeployTarget.Where(query.CertDeployTarget.ID.Eq(created.ID)).First()
	require.NoError(t, err)
	assert.Equal(t, baseSchema, stored.ConfigSchema)
	got = view(path)
	assert.Equal(t, settings.RedactedSensitiveValue, got.Config["cdn_domain"])

	// Entering every value again accepts the new form and records it.
	recorder = request(router, http.MethodPost, path,
		`{"config":{"zone_id":"z2","cdn_domain":"cdn.example.com","api_token":"new-token","cdn_region":""}}`, session)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	stored, err = query.CertDeployTarget.Where(query.CertDeployTarget.ID.Eq(created.ID)).First()
	require.NoError(t, err)
	assert.Equal(t, driftedSchema, stored.ConfigSchema)
	assert.Equal(t, "new-token", stored.Config["api_token"])
	got = view(path)
	assert.Equal(t, "z2", got.Config["zone_id"])
	assert.Equal(t, settings.RedactedSensitiveValue, got.Config["cdn_domain"])
	assert.Equal(t, settings.RedactedSensitiveValue, got.Config["api_token"])
	assert.Equal(t, "", got.Config["cdn_region"])

	// A row saved before fingerprints existed hides every value until every
	// value is entered again.
	legacy := &model.CertDeployTarget{Name: "legacy", Kind: apiTestKind, Config: map[string]string{
		"zone_id": "legacy-zone", "cdn_domain": "legacy.example.com", "api_token": "legacy-token", "cdn_region": "",
	}}
	require.NoError(t, query.CertDeployTarget.Create(legacy))
	legacyPath := "/cert_deploy_targets/" + strconv.FormatUint(legacy.ID, 10)
	got = view(legacyPath)
	assert.Equal(t, settings.RedactedSensitiveValue, got.Config["zone_id"])
	assert.Equal(t, settings.RedactedSensitiveValue, got.Config["cdn_domain"])
	assert.Equal(t, settings.RedactedSensitiveValue, got.Config["api_token"])
	assert.Equal(t, "", got.Config["cdn_region"])

	recorder = request(router, http.MethodPost, legacyPath,
		`{"config":{"zone_id":"`+settings.RedactedSensitiveValue+`","cdn_domain":"`+settings.RedactedSensitiveValue+`","api_token":"`+
			settings.RedactedSensitiveValue+`","cdn_region":""}}`, session)
	require.NotEqual(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), "form changed")
	stored, err = query.CertDeployTarget.Where(query.CertDeployTarget.ID.Eq(legacy.ID)).First()
	require.NoError(t, err)
	assert.Empty(t, stored.ConfigSchema)

	recorder = request(router, http.MethodPost, legacyPath,
		`{"config":{"zone_id":"legacy-zone","cdn_domain":"legacy.example.com","api_token":"legacy-token","cdn_region":""}}`, session)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	stored, err = query.CertDeployTarget.Where(query.CertDeployTarget.ID.Eq(legacy.ID)).First()
	require.NoError(t, err)
	assert.Equal(t, driftedSchema, stored.ConfigSchema)
	got = view(legacyPath)
	assert.Equal(t, "legacy-zone", got.Config["zone_id"])
	assert.Equal(t, settings.RedactedSensitiveValue, got.Config["cdn_domain"])
	assert.Equal(t, settings.RedactedSensitiveValue, got.Config["api_token"])
}
