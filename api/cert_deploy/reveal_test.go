package cert_deploy

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/0xJacky/Nginx-UI/api/certificate"
	"github.com/0xJacky/Nginx-UI/internal/cert/deploy"
	internalmcp "github.com/0xJacky/Nginx-UI/internal/mcp"
	"github.com/0xJacky/Nginx-UI/internal/nodeauth"
	internaluser "github.com/0xJacky/Nginx-UI/internal/user"
	"github.com/0xJacky/Nginx-UI/model"
	"github.com/0xJacky/Nginx-UI/query"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const revealTestRemoteAddr = "192.0.2.10:1234"

func setupRevealTest(t *testing.T) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	source := registerAPISource()
	source.setKinds(nil)
	setupDB(t)
	revealRateLimiter.reset()
	t.Cleanup(revealRateLimiter.reset)
}

func createRevealTarget(t *testing.T, name string, config map[string]string) *model.CertDeployTarget {
	t.Helper()
	target := &model.CertDeployTarget{
		Name:         name,
		Kind:         apiTestKind,
		Config:       config,
		ConfigSchema: deploy.ConfigSchemaFingerprint(apiTestKind),
		Enabled:      true,
	}
	require.NoError(t, query.CertDeployTarget.Create(target))
	return target
}

func createRevealUser(t *testing.T, name string, secondFactor bool) *model.User {
	t.Helper()
	user := &model.User{Name: name, Status: true}
	if secondFactor {
		user.OTPSecret = []byte("enabled")
	}
	require.NoError(t, model.UseDB().Create(user).Error)
	return user
}

func newRevealRouter(serviceToken *internalmcp.ServiceTokenPrincipal, user *model.User) *gin.Engine {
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
	certificate.InitCertificateRouter(g)
	InitRouter(g)
	return router
}

func newRevealNodeRouter(principal *nodeauth.Principal) *gin.Engine {
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(nodeauth.GinPrincipalKey, principal)
		c.Next()
	})
	g := router.Group("/")
	certificate.InitCertificateRouter(g)
	InitRouter(g)
	return router
}

func postReveal(router http.Handler, targetID uint64, body, session, remoteAddr string, secureTransport bool) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost,
		"/cert_deploy_targets/"+strconv.FormatUint(targetID, 10)+"/reveal",
		bytes.NewBufferString(body))
	request.Header.Set("Content-Type", "application/json")
	if session != "" {
		request.Header.Set("X-Secure-Session-ID", session)
	}
	request.RemoteAddr = remoteAddr
	if secureTransport {
		request.TLS = &tls.ConnectionState{}
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func revealBody(t *testing.T, fields ...string) string {
	t.Helper()
	encoded, err := json.Marshal(map[string][]string{"fields": fields})
	require.NoError(t, err)
	return string(encoded)
}

func revealValues(t *testing.T, recorder *httptest.ResponseRecorder) map[string]string {
	t.Helper()
	var response struct {
		Values map[string]string `json:"values"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	return response.Values
}

func revealAuditRows(t *testing.T) []model.CertDeployReveal {
	t.Helper()
	var rows []model.CertDeployReveal
	require.NoError(t, model.UseDB().Order("id").Find(&rows).Error)
	return rows
}

// assertRevealUnauthorized checks a missing or invalid step-up answers with
// the fixed body and carries no hint about the account or the route checks.
func assertRevealUnauthorized(t *testing.T, recorder *httptest.ResponseRecorder) {
	t.Helper()
	require.Equal(t, http.StatusUnauthorized, recorder.Code, recorder.Body.String())
	require.JSONEq(t, `{"message":"Unauthorized"}`, recorder.Body.String())
	for _, hint := range []string{"step_up", "second_factor", "password", "insecure_transport"} {
		assert.NotContains(t, recorder.Body.String(), hint)
	}
}

func TestRevealTargetConfigTransportAndStepUp(t *testing.T) {
	setupRevealTest(t)
	target := createRevealTarget(t, "cdn", map[string]string{"zone_id": "z", "api_token": "stored-token"})
	mfaUser := createRevealUser(t, "mfa", true)
	mfaSession := internaluser.SetSecureSessionID(mfaUser.ID)
	plainUser := createRevealUser(t, "plain", false)
	plainSession := internaluser.SetSecureSessionID(plainUser.ID)

	t.Run("TLS with a verified secure session", func(t *testing.T) {
		revealRateLimiter.reset()
		recorder := postReveal(routerWithUser(mfaUser), target.ID, revealBody(t, "api_token"), mfaSession, revealTestRemoteAddr, true)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		assert.Equal(t, "stored-token", revealValues(t, recorder)["api_token"])
	})
	t.Run("plain HTTP from a remote peer is refused after the step-up", func(t *testing.T) {
		revealRateLimiter.reset()
		recorder := postReveal(routerWithUser(mfaUser), target.ID, revealBody(t, "api_token"), mfaSession, revealTestRemoteAddr, false)
		require.Equal(t, http.StatusForbidden, recorder.Code, recorder.Body.String())
		assert.Contains(t, recorder.Body.String(), "insecure_transport")
	})
	t.Run("plain HTTP without a step-up stays generic", func(t *testing.T) {
		revealRateLimiter.reset()
		recorder := postReveal(routerWithUser(mfaUser), target.ID, revealBody(t, "api_token"), "", revealTestRemoteAddr, false)
		assertRevealUnauthorized(t, recorder)
	})
	t.Run("plain HTTP from loopback is allowed", func(t *testing.T) {
		revealRateLimiter.reset()
		recorder := postReveal(routerWithUser(mfaUser), target.ID, revealBody(t, "api_token"), mfaSession, "127.0.0.1:54321", false)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	})
	t.Run("plain HTTP from IPv6 loopback is allowed", func(t *testing.T) {
		revealRateLimiter.reset()
		recorder := postReveal(routerWithUser(mfaUser), target.ID, revealBody(t, "api_token"), mfaSession, "[::1]:54321", false)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	})
	t.Run("MFA without a secure session is refused", func(t *testing.T) {
		revealRateLimiter.reset()
		recorder := postReveal(routerWithUser(mfaUser), target.ID, revealBody(t, "api_token"), "", revealTestRemoteAddr, true)
		assertRevealUnauthorized(t, recorder)
	})
	t.Run("MFA with an invalid secure session is refused", func(t *testing.T) {
		revealRateLimiter.reset()
		recorder := postReveal(routerWithUser(mfaUser), target.ID, revealBody(t, "api_token"), "invalid", revealTestRemoteAddr, true)
		assertRevealUnauthorized(t, recorder)
	})
	t.Run("account without a second factor must re-authenticate", func(t *testing.T) {
		revealRateLimiter.reset()
		recorder := postReveal(routerWithUser(plainUser), target.ID, revealBody(t, "api_token"), "", revealTestRemoteAddr, true)
		assertRevealUnauthorized(t, recorder)
	})
	t.Run("password re-authentication session unlocks reveal", func(t *testing.T) {
		revealRateLimiter.reset()
		recorder := postReveal(routerWithUser(plainUser), target.ID, revealBody(t, "api_token"), plainSession, revealTestRemoteAddr, true)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	})
}

// routerWithUser keeps the user fixed for one reveal request.
func routerWithUser(user *model.User) http.Handler {
	return newRevealRouter(nil, user)
}

// An unauthenticated crafted request must learn nothing beyond the refusal:
// no transport hint, no step-up hint and no target lookup.
func TestRevealAnonymousRequestsStayGeneric(t *testing.T) {
	setupRevealTest(t)
	target := createRevealTarget(t, "cdn", map[string]string{"zone_id": "z", "api_token": "stored-token"})

	// No user, no session, plain HTTP from a remote peer and a target id that
	// does not exist. The step-up refuses before the transport check and the
	// handler, so every anonymous probe reads the same answer.
	recorder := postReveal(newRevealRouter(nil, nil), target.ID+1000, revealBody(t, "api_token"), "", revealTestRemoteAddr, false)
	assertRevealUnauthorized(t, recorder)
	assert.Empty(t, revealAuditRows(t), "the refusal happens before the handler reads or audits the target")
}

// The handler repeats the marker check as defense in depth and answers with
// the same fixed body when the route guard is absent.
func TestRevealHandlerDefenseUsesGenericBody(t *testing.T) {
	setupRevealTest(t)
	user := createRevealUser(t, "admin", true)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("user", user)
		c.Next()
	})
	router.POST("/cert_deploy_targets/:id/reveal", RevealTargetConfig)

	recorder := postReveal(router, 1, revealBody(t, "api_token"), "", revealTestRemoteAddr, true)
	assertRevealUnauthorized(t, recorder)
	assert.Empty(t, revealAuditRows(t), "the marker check runs before any target read")
}

func TestRevealTargetConfigOnlyReturnsRequestedSecretFields(t *testing.T) {
	setupRevealTest(t)
	target := createRevealTarget(t, "cdn", map[string]string{"zone_id": "z", "api_token": "stored-token"})
	empty := createRevealTarget(t, "empty", map[string]string{"zone_id": "z"})
	user := createRevealUser(t, "admin", true)
	session := internaluser.SetSecureSessionID(user.ID)
	router := newRevealRouter(nil, user)

	revealRateLimiter.reset()
	recorder := postReveal(router, target.ID, revealBody(t, "api_token"), session, revealTestRemoteAddr, true)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, map[string]string{"api_token": "stored-token"}, revealValues(t, recorder))
	assert.NotContains(t, recorder.Body.String(), "zone_id", "the whole configuration is not returned")
	assert.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
	assert.Equal(t, "no-cache", recorder.Header().Get("Pragma"))

	revealRateLimiter.reset()
	recorder = postReveal(router, empty.ID, revealBody(t, "api_token"), session, revealTestRemoteAddr, true)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, map[string]string{"api_token": ""}, revealValues(t, recorder),
		"a declared secret that was not saved reads as empty")

	revealRateLimiter.reset()
	recorder = postReveal(router, target.ID, revealBody(t, "api_token", "api_token"), session, revealTestRemoteAddr, true)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Len(t, revealValues(t, recorder), 1, "a duplicate key is read once")

	// Non-secret and undeclared fields are refused as a whole request.
	revealRateLimiter.reset()
	recorder = postReveal(router, target.ID, revealBody(t, "zone_id"), session, revealTestRemoteAddr, true)
	require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), "invalid_reveal_fields")
	revealRateLimiter.reset()
	recorder = postReveal(router, target.ID, revealBody(t, "unknown_field"), session, revealTestRemoteAddr, true)
	require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())

	// The body may contain field names only, and at most eight distinct ones.
	revealRateLimiter.reset()
	recorder = postReveal(router, target.ID, `{"fields":["api_token"],"value":"leak"}`, session, revealTestRemoteAddr, true)
	require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
	revealRateLimiter.reset()
	recorder = postReveal(router, target.ID, `{"fields":[]}`, session, revealTestRemoteAddr, true)
	require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
	revealRateLimiter.reset()
	fields := make([]string, 9)
	for i := range fields {
		fields[i] = "field_" + strconv.Itoa(i)
	}
	recorder = postReveal(router, target.ID, revealBody(t, fields...), session, revealTestRemoteAddr, true)
	require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())

	rows := revealAuditRows(t)
	require.NotEmpty(t, rows)
	var success, denied int
	for _, row := range rows {
		switch row.Result {
		case model.CertDeployRevealSuccess:
			success++
		case model.CertDeployRevealDenied:
			denied++
		}
		require.NotContains(t, row.Fields, "stored-token")
		require.NotContains(t, row.UserName, "stored-token")
	}
	assert.NotZero(t, success, "successful reveals are audited")
	assert.NotZero(t, denied, "refused reveals are audited")
}

func TestRevealTargetConfigRefusesSchemaDrift(t *testing.T) {
	setupRevealTest(t)
	drifted := createRevealTarget(t, "drifted", map[string]string{"zone_id": "z", "api_token": "stored-token"})
	drifted.ConfigSchema = ""
	require.NoError(t, model.UseDB().Model(drifted).Update("config_schema", "").Error)
	gone := &model.CertDeployTarget{Name: "gone", Kind: "plugin:gone", Config: map[string]string{"api_secret": "gone-secret"}}
	require.NoError(t, query.CertDeployTarget.Create(gone))

	user := createRevealUser(t, "admin", true)
	session := internaluser.SetSecureSessionID(user.ID)
	router := newRevealRouter(nil, user)

	for _, target := range []*model.CertDeployTarget{drifted, gone} {
		revealRateLimiter.reset()
		recorder := postReveal(router, target.ID, revealBody(t, "api_token"), session, revealTestRemoteAddr, true)
		require.Equal(t, http.StatusConflict, recorder.Code, recorder.Body.String())
		assert.Contains(t, recorder.Body.String(), "schema_changed")
	}

	rows := revealAuditRows(t)
	require.Len(t, rows, 2)
	for _, row := range rows {
		assert.Equal(t, model.CertDeployRevealDenied, row.Result)
		assert.Equal(t, "schema_changed", row.Reason)
	}
}

func TestRevealTargetConfigSizeLimit(t *testing.T) {
	setupRevealTest(t)
	large := make([]byte, maxRevealValueBytes+1)
	for i := range large {
		large[i] = 'a'
	}
	target := createRevealTarget(t, "large", map[string]string{"zone_id": "z", "api_token": string(large)})
	user := createRevealUser(t, "admin", true)
	session := internaluser.SetSecureSessionID(user.ID)
	router := newRevealRouter(nil, user)

	revealRateLimiter.reset()
	recorder := postReveal(router, target.ID, revealBody(t, "api_token"), session, revealTestRemoteAddr, true)
	require.Equal(t, http.StatusUnprocessableEntity, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), "value_too_large")
	assert.NotContains(t, recorder.Body.String(), "aaaa")
}

func TestRevealTargetConfigRateLimit(t *testing.T) {
	setupRevealTest(t)
	target := createRevealTarget(t, "cdn", map[string]string{"zone_id": "z", "api_token": "stored-token"})
	user := createRevealUser(t, "admin", true)
	session := internaluser.SetSecureSessionID(user.ID)
	router := newRevealRouter(nil, user)

	for i := 0; i < revealRateMaxRequests; i++ {
		recorder := postReveal(router, target.ID, revealBody(t, "api_token"), session, revealTestRemoteAddr, true)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	}
	recorder := postReveal(router, target.ID, revealBody(t, "api_token"), session, revealTestRemoteAddr, true)
	require.Equal(t, http.StatusTooManyRequests, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), "rate_limited")
	assert.NotEmpty(t, recorder.Header().Get("Retry-After"))

	oldNow := revealRateLimiter.now
	revealRateLimiter.now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	recorder = postReveal(router, target.ID, revealBody(t, "api_token"), session, revealTestRemoteAddr, true)
	revealRateLimiter.now = oldNow
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String(), "the window ends on its own")

	rows := revealAuditRows(t)
	require.Len(t, rows, revealRateMaxRequests+2)
	assert.Equal(t, "rate_limited", rows[revealRateMaxRequests].Reason)
	assert.Equal(t, "[]", rows[revealRateMaxRequests].Fields,
		"a request refused before its body is read records no field names")
}

func TestRevealLimiterCountsConcurrentRequests(t *testing.T) {
	limiter := &revealLimiter{windows: map[uint64]revealWindow{}, now: time.Now}
	const concurrency = 50
	allowed := make([]bool, concurrency)
	var wg sync.WaitGroup
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			allowed[index], _ = limiter.allow(7)
		}(i)
	}
	wg.Wait()

	var allowedCount int
	for _, ok := range allowed {
		if ok {
			allowedCount++
		}
	}
	assert.Equal(t, revealRateMaxRequests, allowedCount)
}

func TestRevealTargetConfigAuditFailsClosed(t *testing.T) {
	setupRevealTest(t)
	target := createRevealTarget(t, "cdn", map[string]string{"zone_id": "z", "api_token": "stored-token"})
	user := createRevealUser(t, "admin", true)
	session := internaluser.SetSecureSessionID(user.ID)
	router := newRevealRouter(nil, user)

	require.NoError(t, model.UseDB().Migrator().DropTable(&model.CertDeployReveal{}))
	recorder := postReveal(router, target.ID, revealBody(t, "api_token"), session, revealTestRemoteAddr, true)
	require.Equal(t, http.StatusInternalServerError, recorder.Code, recorder.Body.String())
	assert.NotContains(t, recorder.Body.String(), "stored-token")
	assert.Contains(t, recorder.Body.String(), "reveal_failed")
}

func TestRevealTargetConfigRejectsNonInteractivePrincipals(t *testing.T) {
	setupRevealTest(t)
	target := createRevealTarget(t, "cdn", map[string]string{"zone_id": "z", "api_token": "stored-token"})

	recorder := postReveal(
		newRevealRouter(&internalmcp.ServiceTokenPrincipal{PublicID: "token", Scopes: []string{model.APITokenScopeWrite}}, nil),
		target.ID, revealBody(t, "api_token"), "", revealTestRemoteAddr, true)
	require.Equal(t, http.StatusForbidden, recorder.Code, recorder.Body.String())

	recorder = postReveal(newRevealNodeRouter(&nodeauth.Principal{CredentialID: "node"}), target.ID,
		revealBody(t, "api_token"), "", revealTestRemoteAddr, true)
	require.Equal(t, http.StatusForbidden, recorder.Code, recorder.Body.String())
}

func TestTargetViewReportsSchemaCurrent(t *testing.T) {
	setupRevealTest(t)
	current := createRevealTarget(t, "current", map[string]string{"zone_id": "z", "api_token": "stored-token"})
	drifted := createRevealTarget(t, "drifted", map[string]string{"zone_id": "z", "api_token": "stored-token"})
	require.NoError(t, model.UseDB().Model(drifted).Update("config_schema", "").Error)
	user := createRevealUser(t, "admin", true)
	router := newRevealRouter(nil, user)

	for _, tc := range []struct {
		target *model.CertDeployTarget
		want   bool
	}{{current, true}, {drifted, false}} {
		request := httptest.NewRequest(http.MethodGet, "/cert_deploy_targets/"+strconv.FormatUint(tc.target.ID, 10), nil)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var view targetView
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &view))
		assert.Equal(t, tc.want, view.SchemaCurrent)
	}
}
