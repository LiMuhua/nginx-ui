package migrate

import (
	"github.com/0xJacky/Nginx-UI/model"
	"github.com/go-gormigrate/gormigrate/v2"
	"gorm.io/gorm"
)

// CreateCertDeployRevealsTable creates the table of the credential reveal
// audit records. AutoMigrate creates it as well on a fresh start; the
// migration keeps the step explicit and idempotent.
var CreateCertDeployRevealsTable = &gormigrate.Migration{
	ID: "20261214000001",
	Migrate: func(tx *gorm.DB) error {
		if tx.Migrator().HasTable(&model.CertDeployReveal{}) {
			return nil
		}
		return tx.Migrator().CreateTable(&model.CertDeployReveal{})
	},
}
