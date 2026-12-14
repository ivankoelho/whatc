package database_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/database"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An admin deletes a preset without renaming it first (the delete is soft, the row keeps its name). The next boot
// recreates the preset under the same name: that must not fail (it used to abort the migration, so the server
// did not start).
func TestCustomRoles_DeletedPresetIsRecreatedAtBoot(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanAll(t, db)
	require.NoError(t, database.SeedPermissionsAndRoles(db))
	org := testutil.CreateTestOrganization(t, db)
	require.NoError(t, database.SeedSystemRolesForOrg(db, org.ID))

	var vendas models.CustomRole
	require.NoError(t, db.Where("organization_id = ? AND profile_key = ?", org.ID, "vendas").First(&vendas).Error)
	require.NoError(t, db.Delete(&vendas).Error)

	require.NoError(t, database.SeedSystemRolesForOrg(db, org.ID), "next boot")

	var again models.CustomRole
	require.NoError(t, db.Where("organization_id = ? AND profile_key = ?", org.ID, "vendas").First(&again).Error)
	assert.NotEqual(t, vendas.ID, again.ID)
	assert.Equal(t, vendas.Name, again.Name)
}

// Two live roles of one organization still cannot share a name.
func TestCustomRoles_LiveNamesStayUnique(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanAll(t, db)
	org := testutil.CreateTestOrganization(t, db)
	mk := func() error {
		return db.Create(&models.CustomRole{BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: org.ID, Name: "Financeiro"}).Error
	}
	require.NoError(t, mk())
	assert.Error(t, mk())
}
