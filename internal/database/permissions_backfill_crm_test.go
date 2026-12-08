package database_test

import (
	"testing"

	"github.com/shridarpatil/whatomate/internal/database"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An organization that existed before etapa 2: its roles get crm.* by the same rules as the seeded roles,
// and the commercial presets seeded at boot (which already carry crm.*) do not make it look migrated.
func TestBackfillCRMStagePermissions_ExistingOrganization(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanAll(t, db)
	require.NoError(t, database.SeedPermissionsAndRoles(db))
	org := testutil.CreateTestOrganization(t, db)

	admin := testutil.CreateTestRoleWithKeys(t, db, org.ID, "admin", []string{"sales_opportunities:read", "settings.general:write"})
	require.NoError(t, db.Model(admin).Updates(map[string]any{"is_system": true, "name": "admin"}).Error)
	manager := testutil.CreateTestRoleWithKeys(t, db, org.ID, "manager-like", []string{"sales_opportunities:read", "sales_opportunities:view_all", "settings.general:write"})
	seller := testutil.CreateTestRoleWithKeys(t, db, org.ID, "seller-like", []string{"sales_opportunities:read", "sales_opportunities:write"})
	supervisor := testutil.CreateTestRoleWithKeys(t, db, org.ID, "supervisor-like", []string{"sales_opportunities:read", "sales_opportunities:view_all"})
	sac := testutil.CreateTestRoleWithKeys(t, db, org.ID, "sac-like", []string{"chat:write", "occurrences.stages:write"})
	// what RunMigrationWithProgress seeds before the backfills run
	preset := testutil.CreateTestRoleWithKeys(t, db, org.ID, "Gerente comercial", []string{"sales_opportunities:read", "crm.stages:read", "crm.stages:write"})
	require.NoError(t, db.Model(preset).Update("profile_key", "gerente_comercial").Error)

	require.NoError(t, database.BackfillCRMStagePermissions(db, testLog()))

	assert.Subset(t, roleKeys(t, db, admin.ID), []string{"crm.stages:read", "crm.stages:write", "crm.stages:delete", "crm.pipelines:write"})
	m := roleKeys(t, db, manager.ID)
	assert.Subset(t, m, []string{"crm.stages:read", "crm.stages:write", "crm.stages:delete"})
	assert.NotContains(t, m, "crm.pipelines:write", "only the system admin gets pipelines")
	s := roleKeys(t, db, seller.ID)
	assert.Contains(t, s, "crm.stages:read")
	assert.NotContains(t, s, "crm.stages:write", "moving deals does not imply managing stages")
	sv := roleKeys(t, db, supervisor.ID)
	assert.Contains(t, sv, "crm.stages:read")
	assert.NotContains(t, sv, "crm.stages:write", "view_all alone is not stage management")
	for _, k := range roleKeys(t, db, sac.ID) {
		assert.NotRegexp(t, `^crm\.`, k, "Protocolos permissions are never reused for the commercial CRM")
	}
}

// Once per organization: an admin who revokes a granted permission is not re-granted at the next boot.
func TestBackfillCRMStagePermissions_IdempotentPerOrganization(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanAll(t, db)
	require.NoError(t, database.SeedPermissionsAndRoles(db))
	org := testutil.CreateTestOrganization(t, db)
	seller := testutil.CreateTestRoleWithKeys(t, db, org.ID, "seller-like", []string{"sales_opportunities:read"})
	manager := testutil.CreateTestRoleWithKeys(t, db, org.ID, "manager-like", []string{"sales_opportunities:read", "settings.general:write"})

	require.NoError(t, database.BackfillCRMStagePermissions(db, testLog()))
	require.Contains(t, roleKeys(t, db, seller.ID), "crm.stages:read")
	require.Contains(t, roleKeys(t, db, manager.ID), "crm.stages:write")

	// the admin takes stage reading away from sellers
	require.NoError(t, db.Exec(`DELETE FROM role_permissions WHERE custom_role_id = ?
		AND permission_id = (SELECT id FROM permissions WHERE resource = ? AND action = ?)`,
		seller.ID, models.ResourceCRMStages, models.ActionRead).Error)

	for i := 0; i < 2; i++ {
		require.NoError(t, database.BackfillCRMStagePermissions(db, testLog()))
	}
	assert.NotContains(t, roleKeys(t, db, seller.ID), "crm.stages:read", "a later boot must not re-grant in a migrated org")
}
