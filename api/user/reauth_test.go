package user

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/0xJacky/Nginx-UI/internal/cache"
	internalCrypto "github.com/0xJacky/Nginx-UI/internal/crypto"
	"github.com/0xJacky/Nginx-UI/internal/middleware"
	"github.com/0xJacky/Nginx-UI/internal/testdb"
	internalUser "github.com/0xJacky/Nginx-UI/internal/user"
	"github.com/0xJacky/Nginx-UI/model"
	"github.com/0xJacky/Nginx-UI/query"
	"github.com/0xJacky/Nginx-UI/settings"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	cosySettings "github.com/uozi-tech/cosy/settings"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

const reauthTestPassword = "correct-password"

type reauthTestFixture struct {
	router     *gin.Engine
	database   *gorm.DB
	plainToken string
	mfaToken   string
	plainUser  *model.User
	mfaUser    *model.User
}

func setupReauthTest(t *testing.T) reauthTestFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cache.InitInMemoryCache()
	t.Cleanup(cache.Shutdown)

	previousJWTSecret := cosySettings.AppSettings.JwtSecret
	cosySettings.AppSettings.JwtSecret = "reauth-test-jwt-secret"
	t.Cleanup(func() { cosySettings.AppSettings.JwtSecret = previousJWTSecret })

	database, err := gorm.Open(sqlite.Open(testdb.DSN(t)), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, database.AutoMigrate(&model.User{}, &model.AuthToken{}, &model.Passkey{}, &model.BanIP{}))
	previousDB := model.UseDB()
	model.Use(database)
	query.Use(database)
	query.SetDefault(database)
	t.Cleanup(func() { model.Use(previousDB) })

	passwordHash, err := bcrypt.GenerateFromPassword([]byte(reauthTestPassword), bcrypt.MinCost)
	require.NoError(t, err)
	plainUser := &model.User{Name: "plain", Status: true, Password: string(passwordHash)}
	require.NoError(t, database.Create(plainUser).Error)
	mfaUser := &model.User{Name: "mfa", Status: true, Password: string(passwordHash), OTPSecret: []byte("enabled")}
	require.NoError(t, database.Create(mfaUser).Error)

	plainPayload, err := internalUser.GenerateJWT(plainUser)
	require.NoError(t, err)
	mfaPayload, err := internalUser.GenerateJWT(mfaUser)
	require.NoError(t, err)

	originalDelay := loginFailureDelay
	loginFailureDelay = func() time.Duration { return 0 }
	t.Cleanup(func() { loginFailureDelay = originalDelay })

	router := gin.New()
	group := router.Group("/api", middleware.AuthRequired())
	InitUserRouter(group)

	return reauthTestFixture{
		router:     router,
		database:   database,
		plainToken: plainPayload.Token,
		mfaToken:   mfaPayload.Token,
		plainUser:  plainUser,
		mfaUser:    mfaUser,
	}
}

func encryptedReauthBody(t *testing.T, password string) string {
	t.Helper()
	params, err := internalCrypto.GetCryptoParams()
	require.NoError(t, err)
	block, _ := pem.Decode([]byte(params.PublicKey))
	require.NotNil(t, block)
	publicKey, err := x509.ParsePKCS1PublicKey(block.Bytes)
	require.NoError(t, err)
	payload, err := json.Marshal(map[string]string{"password": password})
	require.NoError(t, err)
	ciphertext, err := rsa.EncryptPKCS1v15(rand.Reader, publicKey, payload)
	require.NoError(t, err)
	encoded, err := json.Marshal(map[string]string{
		"encrypted_params": base64.StdEncoding.EncodeToString(ciphertext),
	})
	require.NoError(t, err)
	return string(encoded)
}

func reauthRequest(router http.Handler, token, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/api/user/secure_session/password", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", token)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestStartPasswordSecureSession(t *testing.T) {
	fixture := setupReauthTest(t)

	recorder := reauthRequest(fixture.router, fixture.plainToken, encryptedReauthBody(t, reauthTestPassword))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

	var response struct {
		SessionID  string `json:"session_id"`
		SessionTTL int    `json:"session_ttl"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	require.NotEmpty(t, response.SessionID)
	_, err := uuid.Parse(response.SessionID)
	require.NoError(t, err, "the session id is a UUID")
	assert.Equal(t, int(internalUser.SecureSessionDuration().Seconds()), response.SessionTTL)
	assert.True(t, internalUser.VerifySecureSessionID(response.SessionID, fixture.plainUser.ID))
	assert.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
}

func TestStartPasswordSecureSessionRefusesMFA(t *testing.T) {
	fixture := setupReauthTest(t)

	recorder := reauthRequest(fixture.router, fixture.mfaToken, encryptedReauthBody(t, reauthTestPassword))
	require.Equal(t, http.StatusForbidden, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), "second_factor")
	assert.NotContains(t, recorder.Body.String(), "session_id")
}

func TestStartPasswordSecureSessionBansFailedAttempts(t *testing.T) {
	fixture := setupReauthTest(t)
	previousMaxAttempts := settings.AuthSettings.MaxAttempts
	settings.AuthSettings.MaxAttempts = 1
	t.Cleanup(func() { settings.AuthSettings.MaxAttempts = previousMaxAttempts })

	recorder := reauthRequest(fixture.router, fixture.plainToken, encryptedReauthBody(t, "wrong-password"))
	require.Equal(t, http.StatusUnauthorized, recorder.Code, recorder.Body.String())
	assert.NotContains(t, recorder.Body.String(), "wrong-password")

	var ban model.BanIP
	require.NoError(t, fixture.database.First(&ban).Error)
	assert.GreaterOrEqual(t, ban.Attempts, 1)

	recorder = reauthRequest(fixture.router, fixture.plainToken, encryptedReauthBody(t, reauthTestPassword))
	require.Equal(t, http.StatusTooManyRequests, recorder.Code, recorder.Body.String())
}

func TestStartPasswordSecureSessionRequiresEncryptedParams(t *testing.T) {
	fixture := setupReauthTest(t)

	body, err := json.Marshal(map[string]string{"password": reauthTestPassword})
	require.NoError(t, err)
	recorder := reauthRequest(fixture.router, fixture.plainToken, string(body))
	require.NotEqual(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.NotContains(t, recorder.Body.String(), reauthTestPassword)
}

func TestStartPasswordSecureSessionRefusesDemo(t *testing.T) {
	fixture := setupReauthTest(t)
	previousDemo := settings.NodeSettings.Demo
	settings.NodeSettings.Demo = true
	t.Cleanup(func() { settings.NodeSettings.Demo = previousDemo })

	recorder := reauthRequest(fixture.router, fixture.plainToken, encryptedReauthBody(t, reauthTestPassword))
	require.NotEqual(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.NotContains(t, recorder.Body.String(), "session_id")
}
