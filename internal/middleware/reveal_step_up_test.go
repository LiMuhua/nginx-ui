package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/0xJacky/Nginx-UI/internal/cache"
	"github.com/0xJacky/Nginx-UI/internal/testdb"
	internaluser "github.com/0xJacky/Nginx-UI/internal/user"
	"github.com/0xJacky/Nginx-UI/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupRevealStepUpDB(t *testing.T) *model.User {
	t.Helper()

	cache.InitInMemoryCache()
	t.Cleanup(cache.Shutdown)

	db, err := gorm.Open(sqlite.Open(testdb.DSN(t)), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Passkey{}))
	previousDB := model.UseDB()
	model.Use(db)
	t.Cleanup(func() { model.Use(previousDB) })

	user := &model.User{Name: "reveal-step-up", Status: true, OTPSecret: []byte("enabled")}
	require.NoError(t, db.Create(user).Error)
	return user
}

func TestRequireRevealStepUp(t *testing.T) {
	gin.SetMode(gin.TestMode)

	user := setupRevealStepUpDB(t)
	db := model.UseDB()
	plain := &model.User{Name: "reveal-plain", Status: true}
	require.NoError(t, db.Create(plain).Error)
	passkeyUser := &model.User{Name: "reveal-passkey", Status: true}
	require.NoError(t, db.Create(passkeyUser).Error)
	require.NoError(t, db.Create(&model.Passkey{UserID: passkeyUser.ID, Name: "key"}).Error)

	otpSession := internaluser.SetSecureSessionID(user.ID)
	plainSession := internaluser.SetSecureSessionID(plain.ID)
	passkeySession := internaluser.SetSecureSessionID(passkeyUser.ID)

	// The account with a second factor must prove it. Every refusal carries
	// the same generic body, whatever step-up the account would need.
	requireReveal := func(u *model.User) gin.HandlerFunc {
		return func(c *gin.Context) {
			c.Set("user", u)
			c.Next()
		}
	}
	probe := func(u *model.User, handlers ...gin.HandlerFunc) *httptest.ResponseRecorder {
		router := gin.New()
		chain := append([]gin.HandlerFunc{requireReveal(u)}, handlers...)
		chain = append(chain, func(c *gin.Context) { c.Status(http.StatusNoContent) })
		router.POST("/reveal", chain...)
		request := httptest.NewRequest(http.MethodPost, "/reveal", nil)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		return recorder
	}

	t.Run("MFA without a secure session", func(t *testing.T) {
		recorder := probe(user, RequireRevealStepUp())
		assertRevealUnauthorized(t, recorder)
	})
	t.Run("MFA with a valid secure session", func(t *testing.T) {
		recorder := probeWithHeader(user, otpSession, RequireRevealStepUp())
		require.Equal(t, http.StatusNoContent, recorder.Code)
	})
	t.Run("MFA with an invalid secure session", func(t *testing.T) {
		recorder := probeWithHeader(user, "not-a-session", RequireRevealStepUp())
		assertRevealUnauthorized(t, recorder)
	})
	t.Run("missing user", func(t *testing.T) {
		router := gin.New()
		router.POST("/reveal", RequireRevealStepUp(), func(c *gin.Context) {
			c.Status(http.StatusNoContent)
		})
		request := httptest.NewRequest(http.MethodPost, "/reveal", nil)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		assertRevealUnauthorized(t, recorder)
	})
	t.Run("verified marker already set", func(t *testing.T) {
		router := gin.New()
		router.POST("/reveal", func(c *gin.Context) {
			c.Set("user", user)
			c.Set(SecureSessionVerifiedKey, true)
			c.Next()
		}, RequireRevealStepUp(), func(c *gin.Context) {
			c.Status(http.StatusNoContent)
		})
		request := httptest.NewRequest(http.MethodPost, "/reveal", nil)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		require.Equal(t, http.StatusNoContent, recorder.Code)
	})
	t.Run("account without a second factor needs the password session", func(t *testing.T) {
		recorder := probe(plain, RequireRevealStepUp())
		assertRevealUnauthorized(t, recorder)
	})
	t.Run("account without a second factor with its session", func(t *testing.T) {
		recorder := probeWithHeader(plain, plainSession, RequireRevealStepUp())
		require.Equal(t, http.StatusNoContent, recorder.Code)
	})
	t.Run("account without a second factor with an invalid session", func(t *testing.T) {
		recorder := probeWithHeader(plain, otpSession, RequireRevealStepUp())
		assertRevealUnauthorized(t, recorder)
	})
	t.Run("passkey account also needs a second factor", func(t *testing.T) {
		recorder := probeWithHeader(passkeyUser, passkeySession, RequireRevealStepUp())
		require.Equal(t, http.StatusNoContent, recorder.Code)
	})
}

func probeWithHeader(u *model.User, session string, handlers ...gin.HandlerFunc) *httptest.ResponseRecorder {
	router := gin.New()
	chain := append([]gin.HandlerFunc{func(c *gin.Context) {
		c.Set("user", u)
		c.Next()
	}}, handlers...)
	chain = append(chain, func(c *gin.Context) { c.Status(http.StatusNoContent) })
	router.POST("/reveal", chain...)
	request := httptest.NewRequest(http.MethodPost, "/reveal", nil)
	request.Header.Set("X-Secure-Session-ID", session)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

// assertRevealUnauthorized checks every step-up refusal answers with the
// fixed body and carries no hint about the account or the expected step-up.
func assertRevealUnauthorized(t *testing.T, recorder *httptest.ResponseRecorder) {
	t.Helper()
	require.Equal(t, http.StatusUnauthorized, recorder.Code)
	require.JSONEq(t, `{"message":"Unauthorized"}`, recorder.Body.String())
	for _, hint := range []string{"step_up", "second_factor", "password", "secure session"} {
		assert.NotContains(t, recorder.Body.String(), hint)
	}
}
