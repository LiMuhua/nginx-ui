package user

import (
	"net/http"
	"time"

	"github.com/0xJacky/Nginx-UI/api"
	"github.com/0xJacky/Nginx-UI/api/audit"
	"github.com/0xJacky/Nginx-UI/internal/middleware"
	internalUser "github.com/0xJacky/Nginx-UI/internal/user"
	"github.com/gin-gonic/gin"
	"github.com/uozi-tech/cosy"
	"golang.org/x/crypto/bcrypt"
)

// StartPasswordSecureSession issues a short-lived secure session after the
// current password is presented again. It serves accounts with no OTP, 2FA
// or passkey only: an account with a second factor enrolled must complete the
// two-factor step-up and never downgrade to its password. The payload arrives
// encrypted, like login, and the password is never logged.
func StartPasswordSecureSession(c *gin.Context) {
	audit.MarkSensitiveRequest(c)
	audit.MarkSensitiveResponse(c)
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")

	user := api.CurrentUser(c)
	needsSecureSession, err := middleware.UserNeedsSecureSession(user)
	if err != nil {
		cosy.ErrHandler(c, err)
		return
	}
	if needsSecureSession {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
			"message": "This account has a second factor enrolled; complete the two-factor step-up instead",
			"step_up": "second_factor",
		})
		return
	}

	clientIP := c.ClientIP()
	if loginClientBanned(clientIP) {
		respondMaxAttempts(c)
		return
	}

	var json struct {
		Password string `json:"password" binding:"required,max=255,notrim"`
	}
	if !cosy.BindAndValid(c, &json) {
		return
	}

	unlock := loginClientLocks.lock(clientIP)
	defer unlock()
	if loginClientBanned(clientIP) {
		respondMaxAttempts(c)
		return
	}

	if bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(json.Password)) != nil {
		internalUser.BanIP(clientIP)
		// Release the client's lock before the delay, like a failed login.
		unlock()
		time.Sleep(loginFailureDelay())
		c.JSON(http.StatusUnauthorized, gin.H{
			"message": "Current password is invalid",
		})
		return
	}

	internalUser.ClearBanIP(clientIP)
	sessionID := internalUser.SetSecureSessionID(user.ID, user.MFAVersion)

	c.JSON(http.StatusOK, gin.H{
		"session_id":  sessionID,
		"session_ttl": int(internalUser.SecureSessionDuration().Seconds()),
	})
}
