package database_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/database"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// systemRole creates a role shaped like a pre-etapa-2 system role (admin, manager or agent).
func systemRole(t *testing.T, db *gorm.DB, orgID uuid.UUID, name string, keys []string) *models.CustomRole {
	t.Helper()
	r := testutil.CreateTestRoleWithKeys(t, db, orgID, name, keys)
	require.NoError(t, db.Model(r).Updates(map[string]any{"is_system": true, "name": name}).Error)
	return r
}

// The system roles of an organization from before etapa 2 (no crm.* yet).
func legacySystemRoles(t *testing.T, db *gorm.DB, orgID uuid.UUID) (admin, manager, agent *models.CustomRole) {
	t.Helper()
	admin = systemRole(t, db, orgID, "admin", []string{"sales_opportunities:read", "settings.general:write"})
	manager = systemRole(t, db, orgID, "manager", []string{"sales_opportunities:read", "sales_opportunities:view_all", "settings.general:write"})
	agent = systemRole(t, db, orgID, "agent", []string{"sales_opportunities:read", "sales_opportunities:write"})
	return
}

func assertExpectedCRMGrants(t *testing.T, db *gorm.DB, admin, manager, agent *models.CustomRole) {
	t.Helper()
	assert.Subset(t, roleKeys(t, db, admin.ID), []string{"crm.stages:read", "crm.stages:write", "crm.stages:delete", "crm.pipelines:write"})
	m := roleKeys(t, db, manager.ID)
	assert.Subset(t, m, []string{"crm.stages:read", "crm.stages:write", "crm.stages:delete"})
	assert.NotContains(t, m, "crm.pipelines:write", "only the system admin gets pipelines")
	a := roleKeys(t, db, agent.ID)
	assert.Contains(t, a, "crm.stages:read")
	assert.NotContains(t, a, "crm.stages:write", "moving deals does not imply managing stages")
}

// An organization that existed before etapa 2: its roles get crm.* by the same rules as the seeded roles,
// and the commercial presets seeded at boot (which already carry crm.*) do not make it look migrated.
func TestBackfillCRMStagePermissions_ExistingOrganization(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanAll(t, db)
	require.NoError(t, database.SeedPermissionsAndRoles(db))
	org := testutil.CreateTestOrganization(t, db)

	admin, manager, agent := legacySystemRoles(t, db, org.ID)
	customManager := testutil.CreateTestRoleWithKeys(t, db, org.ID, "manager-like", []string{"sales_opportunities:read", "settings.general:write"})
	supervisor := testutil.CreateTestRoleWithKeys(t, db, org.ID, "supervisor-like", []string{"sales_opportunities:read", "sales_opportunities:view_all"})
	sac := testutil.CreateTestRoleWithKeys(t, db, org.ID, "sac-like", []string{"chat:write", "occurrences.stages:write"})
	// what RunMigrationWithProgress seeds before the backfills run
	preset := testutil.CreateTestRoleWithKeys(t, db, org.ID, "Gerente comercial", []string{"sales_opportunities:read", "crm.stages:read", "crm.stages:write"})
	require.NoError(t, db.Model(preset).Update("profile_key", "gerente_comercial").Error)

	require.NoError(t, database.BackfillCRMStagePermissions(db, testLog()))

	assertExpectedCRMGrants(t, db, admin, manager, agent)
	cm := roleKeys(t, db, customManager.ID)
	assert.Subset(t, cm, []string{"crm.stages:read", "crm.stages:write", "crm.stages:delete"})
	assert.NotContains(t, cm, "crm.pipelines:write", "a custom role is never the system admin")
	sv := roleKeys(t, db, supervisor.ID)
	assert.Contains(t, sv, "crm.stages:read")
	assert.NotContains(t, sv, "crm.stages:write", "view_all alone is not stage management")
	for _, k := range roleKeys(t, db, sac.ID) {
		assert.NotRegexp(t, `^crm\.`, k, "Protocolos permissions are never reused for the commercial CRM")
	}
}

// R5: an organization whose admin deleted the Vendas preset and renamed the Supervisor de Loja one. The boot
// recreates both (now born with crm.stages:read) before the backfill; that must not make the org look migrated.
func TestBackfillCRMStagePermissions_RecreatedPresetsDoNotSkipOrganization(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanAll(t, db)
	require.NoError(t, database.SeedPermissionsAndRoles(db))
	org := testutil.CreateTestOrganization(t, db)

	admin, manager, agent := legacySystemRoles(t, db, org.ID)
	custom := testutil.CreateTestRoleWithKeys(t, db, org.ID, "seller-like", []string{"sales_opportunities:read", "sales_opportunities:write"})
	vendas := testutil.CreateTestRoleWithKeys(t, db, org.ID, "Vendas", []string{"sales_opportunities:read"})
	// renamed and then deleted by an admin (a deleted row keeps its name, and custom_roles names are unique per
	// organization even when deleted, so only a renamed preset can be recreated at boot)
	require.NoError(t, db.Model(vendas).Updates(map[string]any{"name": "Vendas (antigo)", "profile_key": "vendas"}).Error)
	require.NoError(t, db.Delete(vendas).Error)
	// renamed before presets had keys: the boot no longer recognizes it
	testutil.CreateTestRoleWithKeys(t, db, org.ID, "Supervisão loja centro", []string{"sales_opportunities:read"})

	// boot order: presets the org is missing are created first, then the backfill
	require.NoError(t, database.SeedTeamProfilesForOrg(db, org.ID))
	var recreated models.CustomRole
	require.NoError(t, db.Where("organization_id = ? AND profile_key = ?", org.ID, "vendas").First(&recreated).Error)
	require.Contains(t, roleKeys(t, db, recreated.ID), "crm.stages:read", "precondition: the recreated preset already carries crm.*")

	require.NoError(t, database.BackfillCRMStagePermissions(db, testLog()))

	assertExpectedCRMGrants(t, db, admin, manager, agent)
	c := roleKeys(t, db, custom.ID)
	assert.Contains(t, c, "crm.stages:read")
	assert.NotContains(t, c, "crm.stages:write")
}

// Once per organization: what an admin revokes from the system roles (or any other role) after the backfill is
// not re-granted at a later boot.
func TestBackfillCRMStagePermissions_IdempotentPerOrganization(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanAll(t, db)
	require.NoError(t, database.SeedPermissionsAndRoles(db))
	org := testutil.CreateTestOrganization(t, db)
	_, manager, agent := legacySystemRoles(t, db, org.ID)
	seller := testutil.CreateTestRoleWithKeys(t, db, org.ID, "seller-like", []string{"sales_opportunities:read"})

	require.NoError(t, database.BackfillCRMStagePermissions(db, testLog()))
	require.Contains(t, roleKeys(t, db, agent.ID), "crm.stages:read")
	require.Contains(t, roleKeys(t, db, manager.ID), "crm.stages:delete")
	require.Contains(t, roleKeys(t, db, seller.ID), "crm.stages:read")

	revoke := func(roleID uuid.UUID, action string) {
		require.NoError(t, db.Exec(`DELETE FROM role_permissions WHERE custom_role_id = ?
			AND permission_id = (SELECT id FROM permissions WHERE resource = ? AND action = ?)`,
			roleID, models.ResourceCRMStages, action).Error)
	}
	revoke(agent.ID, models.ActionRead)
	revoke(manager.ID, models.ActionDelete)
	revoke(seller.ID, models.ActionRead)

	for i := 0; i < 2; i++ {
		require.NoError(t, database.BackfillCRMStagePermissions(db, testLog()))
	}
	assert.NotContains(t, roleKeys(t, db, agent.ID), "crm.stages:read", "a later boot must not re-grant in a migrated org")
	assert.NotContains(t, roleKeys(t, db, manager.ID), "crm.stages:delete")
	assert.NotContains(t, roleKeys(t, db, seller.ID), "crm.stages:read")
}
