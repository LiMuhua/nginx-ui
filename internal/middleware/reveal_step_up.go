package middleware

import (
	"net/http"

	"github.com/0xJacky/Nginx-UI/internal/user"
	"github.com/0xJacky/Nginx-UI/model"
	"github.com/gin-gonic/gin"
	"github.com/uozi-tech/cosy"
	"github.com/uozi-tech/cosy/logger"
)

// RevealUnauthorizedMessage is the fixed body of every reveal authorization
// refusal. It carries no hint about which step-up the endpoint would accept,
// so an unauthenticated probe learns nothing beyond that it was refused.
const RevealUnauthorizedMessage = "Unauthorized"

// RequireRevealStepUp gates the explicit reveal of stored credentials.
//
// An account with a second factor enrolled needs the same verified secure
// session RequireSecureSession checks. RequireRevealStepUp verifies the
// session itself, so a route may rely on this guard alone; when
// RequireSecureSession runs earlier it sets the verified marker, which this
// guard accepts without repeating the check.
//
// An account with no OTP, 2FA or passkey never receives a verified marker, so
// it may instead present the short-lived secure session issued by the password
// re-authentication endpoint. That fallback is accepted only here, never by the
// global RequireSecureSession, so a password session cannot unlock other
// secure-session routes.
//
// Every refusal answers with the same fixed 401 body: telling a second-factor
// account apart from a password account would tell a probe which credential
// the account holds.
func RequireRevealStepUp() gin.HandlerFunc {
	return func(c *gin.Context) {
		if verified, _ := c.Get(SecureSessionVerifiedKey); verified == true {
			c.Next()
			return
		}

		value, ok := c.Get("user")
		if !ok {
			abortRevealStepUp(c, "user_missing")
			return
		}
		cUser, valid := value.(*model.User)
		if !valid || cUser == nil {
			abortRevealStepUp(c, "user_invalid")
			return
		}

		needsSecureSession, err := userNeedsSecureSession(cUser)
		if err != nil {
			cosy.ErrHandler(c, err)
			c.Abort()
			return
		}

		ssid := c.GetHeader("X-Secure-Session-ID")
		if needsSecureSession && ssid == "" {
			ssid = c.Query("X-Secure-Session-ID")
		}
		if ssid == "" || !user.VerifySecureSessionID(ssid, cUser.ID) {
			if needsSecureSession {
				abortRevealStepUp(c, "second_factor_session_missing_or_invalid")
				return
			}
			abortRevealStepUp(c, "password_session_missing_or_invalid")
			return
		}

		c.Set(SecureSessionVerifiedKey, true)
		c.Next()
	}
}

// abortRevealStepUp refuses a reveal with one fixed body and logs the internal
// cause server-side. The log carries no presented session ID, user token or
// stored value.
func abortRevealStepUp(c *gin.Context, cause string) {
	logger.GetLogger().Warnw("cert-deploy reveal step-up refused",
		"cause", cause, "method", c.Request.Method, "path", c.FullPath())
	c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
		"message": RevealUnauthorizedMessage,
	})
}

// UserNeedsSecureSession reports whether the account has OTP, 2FA or passkey
// enrolled, so it must prove a second factor instead of re-authenticating with
// its password. It keeps the check in the middleware package, next to the
// guard that relies on it.
func UserNeedsSecureSession(cUser *model.User) (bool, error) {
	return userNeedsSecureSession(cUser)
}
