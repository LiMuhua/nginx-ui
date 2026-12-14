package migrate

import (
	"testing"

	"github.com/0xJacky/Nginx-UI/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestCreateCertDeployRevealsTable(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)

	require.NoError(t, CreateCertDeployRevealsTable.Migrate(database))
	assert.True(t, database.Migrator().HasTable(&model.CertDeployReveal{}))
	assert.True(t, database.Migrator().HasIndex(&model.CertDeployReveal{}, "idx_cert_deploy_reveals_user_id"))
	assert.True(t, database.Migrator().HasIndex(&model.CertDeployReveal{}, "idx_cert_deploy_reveals_target_id"))
	assert.True(t, database.Migrator().HasIndex(&model.CertDeployReveal{}, "idx_cert_deploy_reveals_created_at"))

	// A stored row keeps its values through the migration running again.
	require.NoError(t, database.Exec(`INSERT INTO cert_deploy_reveals
		(id, created_at, user_id, user_name, target_id, kind, fields, client_ip, result, reason)
		VALUES (1, '2026-12-14 00:00:00', 7, 'admin', 3, 'plugin:mycdn', '["api_token"]', '192.0.2.1', 'success', 'ok')`).Error)
	require.NoError(t, CreateCertDeployRevealsTable.Migrate(database))

	var reason string
	require.NoError(t, database.Raw("SELECT reason FROM cert_deploy_reveals WHERE id = 1").Scan(&reason).Error)
	assert.Equal(t, "ok", reason)
}
