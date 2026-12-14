package middleware

import (
	"net/http"

	"github.com/0xJacky/Nginx-UI/internal/user"
	"github.com/0xJacky/Nginx-UI/model"
	"github.com/gin-gonic/gin"
	"github.com/uozi-tech/cosy"
)

// RequireRevealStepUp gates the explicit reveal of stored credentials.
//
// An account with a second factor enrolled needs the same verified secure
// session RequireSecureSession checks, and the request carries its marker when
// that middleware runs before this one. RequireRevealStepUp verifies the
// session itself as well, so the route cannot accidentally weaken if that
// middleware is removed.
//
// An account with no OTP, 2FA or passkey never receives a verified marker, so
// it may instead present the short-lived secure session issued by the password
// re-authentication endpoint. That fallback is accepted only here, never by the
// global RequireSecureSession, so a password session cannot unlock other
// secure-session routes.
func RequireRevealStepUp() gin.HandlerFunc {
	return func(c *gin.Context) {
		if verified, _ := c.Get(SecureSessionVerifiedKey); verified == true {
			c.Next()
			return
		}

		value, ok := c.Get("user")
		if !ok {
			abortRevealStepUp(c, "second_factor")
			return
		}
		cUser, valid := value.(*model.User)
		if !valid || cUser == nil {
			abortRevealStepUp(c, "second_factor")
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
				abortRevealStepUp(c, "second_factor")
				return
			}
			abortRevealStepUp(c, "password")
			return
		}

		c.Set(SecureSessionVerifiedKey, true)
		c.Next()
	}
}

func abortRevealStepUp(c *gin.Context, stepUp string) {
	message := "A verified secure session is required to reveal this value"
	if stepUp == "password" {
		message = "Re-authenticate with your password to reveal this value"
	}
	c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
		"message": message,
		"step_up": stepUp,
	})
}

// UserNeedsSecureSession reports whether the account has OTP, 2FA or passkey
// enrolled, so it must prove a second factor instead of re-authenticating with
// its password. It keeps the check in the middleware package, next to the
// guard that relies on it.
func UserNeedsSecureSession(cUser *model.User) (bool, error) {
	return userNeedsSecureSession(cUser)
}
