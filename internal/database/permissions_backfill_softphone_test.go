package database_test

import (
	"strings"
	"testing"

	"github.com/shridarpatil/whatomate/internal/database"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBackfillSoftphonePermissions(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanAll(t, db)
	require.NoError(t, database.SeedPermissionsAndRoles(db))

	org := testutil.CreateTestOrganization(t, db)
	softphone := func(role *models.CustomRole) []string {
		var out []string
		for _, k := range roleKeys(t, db, role.ID) {
			if strings.HasPrefix(k, "sip_") {
				out = append(out, k)
			}
		}
		return out
	}
	admin := testutil.CreateTestRoleExact(t, db, org.ID, "admin", true, false, nil)
	manager := testutil.CreateTestRoleExact(t, db, org.ID, "manager", true, false, nil)
	agent := testutil.CreateTestRoleExact(t, db, org.ID, "agent", true, true, nil)
	custom := testutil.CreateTestRoleWithKeys(t, db, org.ID, "custom", []string{"analytics:read"})

	require.NoError(t, database.BackfillSoftphonePermissions(db, testLog()))
	use := []string{"sip_calls:read", "sip_calls:write"}
	assert.Len(t, softphone(admin), 5)
	assert.ElementsMatch(t, use, softphone(manager))
	assert.ElementsMatch(t, use, softphone(agent))
	assert.Empty(t, softphone(custom), "custom roles are never touched")

	require.NoError(t, db.Exec("DELETE FROM role_permissions WHERE custom_role_id = ?", agent.ID).Error)
	require.NoError(t, database.BackfillSoftphonePermissions(db, testLog()))
	assert.Empty(t, softphone(agent), "a revocation is not undone at the next boot")
}
