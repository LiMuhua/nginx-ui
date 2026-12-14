package model

import "time"

// Outcomes of a certificate deployment.
const (
	CertDeploymentOK     = "ok"
	CertDeploymentFailed = "failed"
)

// CertDeployTargetKindPluginPrefix marks a deploy target kind a plugin
// provides.
const CertDeployTargetKindPluginPrefix = "plugin:"

// CertDeployTarget is an external place issued certificates are pushed to,
// such as a CDN or a load balancer, served by a cert.deploy plugin.
type CertDeployTarget struct {
	Model
	Name string `json:"name" cosy:"add:required;update:omitempty" gorm:"not null"`
	// Kind is "plugin:<code>", the target kind of a cert.deploy plugin.
	Kind string `json:"kind" cosy:"add:required;update:omitempty" gorm:"index;not null"`
	// Config holds the values of the target form. They are credentials, so
	// they are encrypted at rest.
	Config map[string]string `json:"config" cosy:"add:omitempty;update:omitempty" gorm:"serializer:json[aes]"`
	// ConfigSchema fingerprints the target kind form Config was saved with. A
	// target whose current form differs is redacted entirely, so a field that
	// stops being secret cannot expose stored credentials.
	ConfigSchema string `json:"-" gorm:"size:64"`
	// CertID binds the target to one certificate, 0 binds every certificate.
	CertID uint64 `json:"cert_id" cosy:"add:omitempty;update:omitempty" gorm:"index"`
	// Enabled has no column default, so a target created disabled stays so.
	Enabled bool `json:"enabled" cosy:"add:omitempty;update:omitempty" gorm:"index"`
}

// Matches reports whether the target is bound to a certificate.
func (t *CertDeployTarget) Matches(certID uint64) bool {
	return t.CertID == 0 || t.CertID == certID
}

// Outcomes of a request to reveal stored credentials.
const (
	// CertDeployRevealSuccess returned the requested values.
	CertDeployRevealSuccess = "success"
	// CertDeployRevealDenied refused the request before any value was read.
	CertDeployRevealDenied = "denied"
	// CertDeployRevealError failed while reading or recording the request.
	CertDeployRevealError = "error"
)

// CertDeployReveal records one explicit request to read stored credentials of
// a target. It keeps only metadata: who asked, for which target and fields,
// from which address, and what the request resulted in. A revealed value is
// never stored here.
type CertDeployReveal struct {
	ID        uint64    `gorm:"primary_key" json:"id"`
	CreatedAt time.Time `json:"created_at" gorm:"index"`
	UserID    uint64    `json:"user_id" gorm:"index"`
	UserName  string    `json:"user_name" gorm:"size:255"`
	TargetID  uint64    `json:"target_id" gorm:"index"`
	Kind      string    `json:"kind" gorm:"size:64"`
	// Fields is the JSON array of the field keys the request named.
	Fields   string `json:"fields" gorm:"type:text"`
	ClientIP string `json:"client_ip" gorm:"size:64"`
	Result   string `json:"result" gorm:"size:32"`
	Reason   string `json:"reason" gorm:"size:64"`
}

// CertDeployment records the outcome of pushing one certificate to one
// target, after every attempt the run made.
type CertDeployment struct {
	ID       uint64 `gorm:"primary_key" json:"id"`
	TargetID uint64 `json:"target_id" gorm:"index:idx_cert_deployments_target_cert"`
	CertID   uint64 `json:"cert_id" gorm:"index:idx_cert_deployments_target_cert"`
	// Status is CertDeploymentOK or CertDeploymentFailed.
	Status string `json:"status"`
	// Message is what the plugin answered, or the error of the last attempt.
	Message   string    `json:"message"`
	Attempts  int       `json:"attempts"`
	CreatedAt time.Time `json:"created_at" gorm:"index"`
}
