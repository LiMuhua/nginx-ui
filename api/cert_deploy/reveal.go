package cert_deploy

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/0xJacky/Nginx-UI/api"
	"github.com/0xJacky/Nginx-UI/api/audit"
	"github.com/0xJacky/Nginx-UI/internal/cert/deploy"
	"github.com/0xJacky/Nginx-UI/internal/middleware"
	"github.com/0xJacky/Nginx-UI/model"
	"github.com/0xJacky/Nginx-UI/query"
	"github.com/gin-gonic/gin"
	"github.com/spf13/cast"
	"github.com/uozi-tech/cosy/logger"
	"gorm.io/gorm"
)

const (
	// maxRevealFields bounds one request. A maintenance task reads a few
	// fields, never the whole form.
	maxRevealFields = 8
	// maxRevealFieldBytes bounds one field key.
	maxRevealFieldBytes = 128
	// maxRevealRequestBytes bounds the request body.
	maxRevealRequestBytes = 8 << 10
	// maxRevealValueBytes bounds one returned value.
	maxRevealValueBytes = 16 << 10
	// maxRevealTotalBytes bounds every returned value together.
	maxRevealTotalBytes = 64 << 10

	// revealRateWindow and revealRateMaxRequests cap reveal requests per
	// account. It stays in memory only: reveal works on the node that stores
	// the target, so each node counts its own requests.
	revealRateWindow      = time.Minute
	revealRateMaxRequests = 5
)

// revealWindow counts reveal requests of one account in a fixed window that
// starts with the first request.
type revealWindow struct {
	requests  int
	expiresAt time.Time
}

// revealLimiter keeps the per-account reveal counter. It lives in memory and
// starts no cleanup goroutine: an expired window is replaced lazily.
type revealLimiter struct {
	mu      sync.Mutex
	windows map[uint64]revealWindow
	now     func() time.Time
}

var revealRateLimiter = &revealLimiter{windows: map[uint64]revealWindow{}, now: time.Now}

// allow counts one request of userID. It reports whether the request may
// proceed and, when it may not, how long until the window ends.
func (l *revealLimiter) allow(userID uint64) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	window, ok := l.windows[userID]
	if !ok || !now.Before(window.expiresAt) {
		window = revealWindow{expiresAt: now.Add(revealRateWindow)}
	}
	if window.requests >= revealRateMaxRequests {
		l.windows[userID] = window
		return false, window.expiresAt.Sub(now)
	}
	window.requests++
	l.windows[userID] = window
	return true, 0
}

// reset forgets every window. The API tests use it between cases.
func (l *revealLimiter) reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.windows = map[uint64]revealWindow{}
}

// revealRequest names the stored fields a read asks for.
type revealRequest struct {
	Fields []string `json:"fields"`
}

// RevealTargetConfig returns explicitly requested stored secret fields of one
// target. It never returns the whole configuration, and the values are read
// only for an interactive administrator who passed the reveal step-up.
func RevealTargetConfig(c *gin.Context) {
	audit.MarkSensitiveResponse(c)
	setRevealResponseHeaders(c)

	// The route guard sets this marker. Checking it here as well keeps the
	// handler from reading values if the guard is ever dropped from the chain.
	// The refusal repeats the guard's generic body, never a step-up hint.
	if !middleware.VerifiedSecureSession(c, middleware.RevealUnauthorizedMessage) {
		return
	}

	user := api.CurrentUser(c)
	targetID := cast.ToUint64(c.Param("id"))

	if allowed, retryAfter := revealRateLimiter.allow(user.ID); !allowed {
		auditReveal(c, user, targetID, "", nil, model.CertDeployRevealDenied, "rate_limited")
		seconds := max(1, int(math.Ceil(retryAfter.Seconds())))
		c.Header("Retry-After", strconv.Itoa(seconds))
		abortReveal(c, http.StatusTooManyRequests, "too many reveal requests", "rate_limited")
		return
	}

	fields, ok := readRevealFields(c)
	if !ok {
		auditReveal(c, user, targetID, "", nil, model.CertDeployRevealDenied, "invalid_fields")
		abortReveal(c, http.StatusBadRequest, "fields must name 1 to 8 declared secret fields", "invalid_reveal_fields")
		return
	}

	target, err := query.CertDeployTarget.Where(query.CertDeployTarget.ID.Eq(targetID)).First()
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			auditReveal(c, user, targetID, "", fields, model.CertDeployRevealDenied, "target_not_found")
			abortReveal(c, http.StatusNotFound, "cert deploy target not found", "not_found")
			return
		}
		logger.GetLogger().Errorw("cert-deploy reveal cannot read target",
			"target_id", targetID, "user_id", user.ID, "error", err)
		auditReveal(c, user, targetID, "", fields, model.CertDeployRevealError, "read_failed")
		abortReveal(c, http.StatusInternalServerError, "failed to reveal the stored configuration", "reveal_failed")
		return
	}

	kind := target.Kind
	current := deploy.ConfigSchemaFingerprint(kind)
	if current == "" || target.ConfigSchema != current {
		// A form change may have made a stored secret non-secret or the
		// plugin that declares the fields may be gone. Values must be
		// entered and saved again before any of them can be revealed.
		auditReveal(c, user, targetID, kind, fields, model.CertDeployRevealDenied, "schema_changed")
		abortReveal(c, http.StatusConflict, "the target form changed; enter every value again", "schema_changed")
		return
	}

	offered, served := deploy.KindOf(kind)
	if !served {
		auditReveal(c, user, targetID, kind, fields, model.CertDeployRevealDenied, "schema_changed")
		abortReveal(c, http.StatusConflict, "the target form changed; enter every value again", "schema_changed")
		return
	}
	secretFields := make(map[string]struct{}, len(offered.Fields))
	for _, field := range offered.Fields {
		if field.Secret {
			secretFields[field.Key] = struct{}{}
		}
	}
	for _, field := range fields {
		if _, declared := secretFields[field]; !declared {
			auditReveal(c, user, targetID, kind, fields, model.CertDeployRevealDenied, "invalid_fields")
			abortReveal(c, http.StatusBadRequest, "fields must name 1 to 8 declared secret fields", "invalid_reveal_fields")
			return
		}
	}

	values := make(map[string]string, len(fields))
	totalBytes := 0
	for _, field := range fields {
		value := target.Config[field]
		valueBytes := len([]byte(value))
		if valueBytes > maxRevealValueBytes || totalBytes+valueBytes > maxRevealTotalBytes {
			auditReveal(c, user, targetID, kind, fields, model.CertDeployRevealDenied, "value_too_large")
			abortReveal(c, http.StatusUnprocessableEntity, "stored value exceeds the reveal size limit", "value_too_large")
			return
		}
		totalBytes += valueBytes
		values[field] = value
	}

	if err := recordRevealAudit(c, user, targetID, kind, fields, model.CertDeployRevealSuccess, "ok"); err != nil {
		// Fail closed: without the audit record the values stay unread.
		logger.GetLogger().Errorw("cert-deploy reveal cannot record the audit row",
			"target_id", targetID, "user_id", user.ID, "error", err)
		abortReveal(c, http.StatusInternalServerError, "failed to reveal the stored configuration", "reveal_failed")
		return
	}

	c.JSON(http.StatusOK, gin.H{"values": values})
}

// setRevealResponseHeaders keeps a revealed value out of every cache.
func setRevealResponseHeaders(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.Header("X-Content-Type-Options", "nosniff")
}

// readRevealFields parses and validates the request body. It refuses unknown
// members, more than maxRevealFields distinct keys, empty keys and oversized
// bodies, and it returns the requested keys only: the body never carries a
// value.
func readRevealFields(c *gin.Context) ([]string, bool) {
	body := http.MaxBytesReader(c.Writer, c.Request.Body, maxRevealRequestBytes)
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()

	var request revealRequest
	if err := decoder.Decode(&request); err != nil {
		return nil, false
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, false
	}
	return normalizeRevealFields(request.Fields)
}

// normalizeRevealFields deduplicates the requested keys and bounds their
// number and length.
func normalizeRevealFields(requested []string) ([]string, bool) {
	seen := make(map[string]struct{}, len(requested))
	fields := make([]string, 0, len(requested))
	for _, field := range requested {
		if field == "" || len(field) > maxRevealFieldBytes {
			return nil, false
		}
		if _, duplicate := seen[field]; duplicate {
			continue
		}
		seen[field] = struct{}{}
		fields = append(fields, field)
	}
	if len(fields) < 1 || len(fields) > maxRevealFields {
		return nil, false
	}
	return fields, true
}

// recordRevealAudit writes one metadata-only audit row. The revealed values
// are never part of it.
func recordRevealAudit(c *gin.Context, user *model.User, targetID uint64, kind string, fields []string, result, reason string) error {
	encodedFields := []byte("[]")
	if len(fields) > 0 {
		if encoded, err := json.Marshal(fields); err == nil {
			encodedFields = encoded
		}
	}
	row := model.CertDeployReveal{
		UserID:   user.ID,
		UserName: user.Name,
		TargetID: targetID,
		Kind:     kind,
		Fields:   string(encodedFields),
		ClientIP: c.ClientIP(),
		Result:   result,
		Reason:   reason,
	}
	return model.UseDB().Create(&row).Error
}

// auditReveal records a refusal or read failure without failing the request
// again: no value was returned on those paths. The error is logged.
func auditReveal(c *gin.Context, user *model.User, targetID uint64, kind string, fields []string, result, reason string) {
	if err := recordRevealAudit(c, user, targetID, kind, fields, result, reason); err != nil {
		logger.GetLogger().Errorw("cert-deploy reveal cannot record the audit row",
			"target_id", targetID, "user_id", user.ID, "error", err)
	}
}

func abortReveal(c *gin.Context, status int, message, code string) {
	c.AbortWithStatusJSON(status, gin.H{
		"message": message,
		"code":    code,
	})
}

// revealLocalTransport refuses a reveal over plain HTTP unless the direct
// peer is loopback. Transport-layer protection is required because the
// response carries credentials in plain text. The check reads the direct peer
// address, not a forwarded header: a TLS-terminating reverse proxy is trusted
// only when it connects from loopback, so a remote proxy over plain HTTP
// stays refused.
func revealLocalTransport() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.TLS != nil || isLoopbackPeer(c.Request.RemoteAddr) {
			c.Next()
			return
		}
		abortReveal(c, http.StatusForbidden,
			"revealing stored credentials requires HTTPS unless the direct peer is loopback",
			"insecure_transport")
	}
}

// isLoopbackPeer reports whether the direct peer address is 127.0.0.1/::1.
func isLoopbackPeer(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}
