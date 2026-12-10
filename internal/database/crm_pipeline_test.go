package database_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/database"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func crmOpp(t *testing.T, db *gorm.DB, orgID uuid.UUID, stage models.SalesOpportunityStage, status models.SalesOpportunityStatus) *models.SalesOpportunity {
	t.Helper()
	contact := testutil.CreateTestContact(t, db, orgID)
	opp := &models.SalesOpportunity{
		OrganizationID:    orgID,
		ContactID:         contact.ID,
		OpportunityNumber: "OPP-" + uuid.NewString()[:8],
		Stage:             stage,
		Status:            status,
		StageChangedAt:    time.Now(),
	}
	require.NoError(t, db.Create(opp).Error)
	return opp
}

// asPreRelease puts orgs back in the shape they had before etapa 1: no pipeline, no stage_id.
func asPreRelease(t *testing.T, db *gorm.DB, orgIDs ...uuid.UUID) {
	t.Helper()
	require.NoError(t, db.Exec(`UPDATE sales_opportunities SET stage_id = NULL WHERE organization_id IN ?`, orgIDs).Error)
	require.NoError(t, db.Exec(`UPDATE sales_opportunity_events SET from_stage_id = NULL, to_stage_id = NULL, from_stage_name = NULL, to_stage_name = NULL WHERE organization_id IN ?`, orgIDs).Error)
	require.NoError(t, db.Exec(`DELETE FROM crm_stages WHERE organization_id IN ?`, orgIDs).Error)
	require.NoError(t, db.Exec(`DELETE FROM crm_pipelines WHERE organization_id IN ?`, orgIDs).Error)
}

func crmStages(t *testing.T, db *gorm.DB, orgID uuid.UUID) []models.CRMStage {
	t.Helper()
	var s []models.CRMStage
	require.NoError(t, db.Where("organization_id = ?", orgID).Order("position").Find(&s).Error)
	return s
}

// Data that existed before the release: opportunities and events with only the enum, no pipeline.
// The boot backfill must give each opportunity the stage that matches its enum, change nothing
// else, and a second (and third) boot must not duplicate anything.
func TestEnsureCRMPipelines_BackfillsExistingDataAndIsIdempotent(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanAll(t, db)
	org := testutil.CreateTestOrganization(t, db)
	empty := testutil.CreateTestOrganization(t, db)

	opps := map[models.SalesOpportunityStage]*models.SalesOpportunity{
		models.SalesOpportunityStagePotencial:      crmOpp(t, db, org.ID, models.SalesOpportunityStagePotencial, models.SalesOpportunityStatusAberta),
		models.SalesOpportunityStageAbrirOrcamento: crmOpp(t, db, org.ID, models.SalesOpportunityStageAbrirOrcamento, models.SalesOpportunityStatusPerdida),
		models.SalesOpportunityStageDirecionada:    crmOpp(t, db, org.ID, models.SalesOpportunityStageDirecionada, models.SalesOpportunityStatusConvertida),
	}
	from, to := models.SalesOpportunityStagePotencial, models.SalesOpportunityStageAbrirOrcamento
	ev := &models.SalesOpportunityEvent{OrganizationID: org.ID, SalesOpportunityID: opps[to].ID,
		Type: models.SalesOpportunityEventStageChanged, FromStage: &from, ToStage: &to, Source: "manual"}
	require.NoError(t, db.Create(ev).Error)
	asPreRelease(t, db, org.ID, empty.ID)

	var before []models.SalesOpportunity
	require.NoError(t, db.Where("organization_id = ?", org.ID).Order("id").Find(&before).Error)
	for _, o := range before {
		require.Nil(t, o.StageID, "precondition: pre-release rows have no stage_id")
	}

	for i := 0; i < 3; i++ {
		require.NoError(t, database.EnsureCRMPipelines(db), "boot %d", i+1)
	}

	for _, o := range []uuid.UUID{org.ID, empty.ID} {
		var n int64
		db.Model(&models.CRMPipeline{}).Where("organization_id = ?", o).Count(&n)
		assert.EqualValues(t, 1, n, "exactly one pipeline per org after 3 boots")
		var p models.CRMPipeline
		require.NoError(t, db.Where("organization_id = ?", o).First(&p).Error)
		assert.Equal(t, "Vendas", p.Name, "existing orgs get the Vendas pipeline")
		assert.True(t, p.IsDefault)
		stages := crmStages(t, db, o)
		require.Len(t, stages, 3, "org without opportunities also gets the 3 stages, once")
		assert.Equal(t, []string{"Potencial", "Abrir orçamento", "Direcionada"}, []string{stages[0].Name, stages[1].Name, stages[2].Name})
		assert.True(t, stages[2].RequiresDirecionamento)
		require.NotNil(t, stages[2].SLADays)
		assert.Equal(t, 7, *stages[2].SLADays)
	}

	byKey := map[models.SalesOpportunityStage]uuid.UUID{}
	for _, s := range crmStages(t, db, org.ID) {
		byKey[*s.LegacyKey] = s.ID
	}
	var after []models.SalesOpportunity
	require.NoError(t, db.Where("organization_id = ?", org.ID).Order("id").Find(&after).Error)
	require.Len(t, after, len(before), "no opportunity lost or added")
	for i, o := range after {
		require.NotNil(t, o.StageID)
		assert.Equal(t, byKey[o.Stage], *o.StageID, "stage_id matches the enum")
		b := before[i]
		assert.Equal(t, b.Stage, o.Stage, "enum untouched")
		assert.Equal(t, b.Status, o.Status, "status untouched")
		assert.True(t, b.StageChangedAt.Equal(o.StageChangedAt), "SLA clock untouched")
		assert.True(t, b.UpdatedAt.Equal(o.UpdatedAt), "backfill does not bump updated_at")
	}

	var e models.SalesOpportunityEvent
	require.NoError(t, db.First(&e, ev.ID).Error)
	require.NotNil(t, e.FromStageID)
	require.NotNil(t, e.ToStageID)
	assert.Equal(t, byKey[from], *e.FromStageID)
	assert.Equal(t, "Abrir orçamento", *e.ToStageName)
}

// A soft-deleted organization gets no pipeline unless it has opportunities: those still need a
// stage_id, so the backfill never leaves one behind.
func TestEnsureCRMPipelines_SkipsDeletedOrgsWithoutOpportunities(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanAll(t, db)
	gone := testutil.CreateTestOrganization(t, db)
	goneWithDeals := testutil.CreateTestOrganization(t, db)
	crmOpp(t, db, goneWithDeals.ID, models.SalesOpportunityStagePotencial, models.SalesOpportunityStatusAberta)
	asPreRelease(t, db, gone.ID, goneWithDeals.ID)
	require.NoError(t, db.Delete(&models.Organization{}, "id IN ?", []uuid.UUID{gone.ID, goneWithDeals.ID}).Error)

	require.NoError(t, database.EnsureCRMPipelines(db))

	var n int64
	db.Model(&models.CRMPipeline{}).Where("organization_id = ?", gone.ID).Count(&n)
	assert.Zero(t, n, "deleted org without opportunities gets no pipeline")
	assert.Empty(t, crmStages(t, db, gone.ID))
	db.Model(&models.CRMPipeline{}).Where("organization_id = ?", goneWithDeals.ID).Count(&n)
	assert.EqualValues(t, 1, n, "deleted org with opportunities still gets its pipeline")
	var missing int64
	db.Model(&models.SalesOpportunity{}).Where("organization_id = ? AND stage_id IS NULL", goneWithDeals.ID).Count(&missing)
	assert.Zero(t, missing)
}

// After the release, the handlers still write only the enum: the trigger keeps stage_id and the
// event snapshot in step, and a renamed stage never rewrites an event already recorded.
func TestCRMStageTriggers_FollowTheLegacyEnum(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanAll(t, db)
	org := testutil.CreateTestOrganization(t, db) // seeds the pipeline
	require.NoError(t, database.SeedCRMPipelineForOrg(db, org.ID), "seeding again is a no-op")
	stages := crmStages(t, db, org.ID)
	require.Len(t, stages, 3)

	opp := crmOpp(t, db, org.ID, models.SalesOpportunityStagePotencial, models.SalesOpportunityStatusAberta)
	var got models.SalesOpportunity
	require.NoError(t, db.First(&got, opp.ID).Error)
	assert.Equal(t, stages[0].ID, *got.StageID, "insert fills stage_id")

	// exactly how ChangeSalesOpportunityStage writes today: a map Update of the enum only
	require.NoError(t, db.Model(&models.SalesOpportunity{}).Where("id = ?", opp.ID).
		Updates(map[string]any{"stage": models.SalesOpportunityStageDirecionada}).Error)
	require.NoError(t, db.First(&got, opp.ID).Error)
	assert.Equal(t, stages[2].ID, *got.StageID, "enum update moves stage_id")

	// an update that does not touch the stage leaves it alone
	require.NoError(t, db.Model(&models.SalesOpportunity{}).Where("id = ?", opp.ID).Update("loss_notes", "x").Error)
	require.NoError(t, db.First(&got, opp.ID).Error)
	assert.Equal(t, stages[2].ID, *got.StageID)

	from, to := models.SalesOpportunityStagePotencial, models.SalesOpportunityStageDirecionada
	ev := &models.SalesOpportunityEvent{OrganizationID: org.ID, SalesOpportunityID: opp.ID,
		Type: models.SalesOpportunityEventStageChanged, FromStage: &from, ToStage: &to, Source: "manual"}
	require.NoError(t, db.Create(ev).Error)
	require.NoError(t, db.Model(&models.CRMStage{}).Where("id = ?", stages[2].ID).Update("name", "Renomeada").Error)

	var e models.SalesOpportunityEvent
	require.NoError(t, db.First(&e, ev.ID).Error)
	assert.Equal(t, stages[0].ID, *e.FromStageID)
	assert.Equal(t, stages[2].ID, *e.ToStageID)
	assert.Equal(t, "Direcionada", *e.ToStageName, "rename does not rewrite history")
}

// The backfill refuses to finish with an opportunity it could not place, and rolls back.
func TestEnsureCRMPipelines_AbortsWhenAnOpportunityCannotBePlaced(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanAll(t, db)
	org := testutil.CreateTestOrganization(t, db)
	opp := crmOpp(t, db, org.ID, models.SalesOpportunityStagePotencial, models.SalesOpportunityStatusAberta)
	require.NoError(t, db.Exec(`UPDATE sales_opportunities SET stage = 'desconhecida' WHERE id = ?`, opp.ID).Error)
	asPreRelease(t, db, org.ID)

	err := database.EnsureCRMPipelines(db)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "without stage_id")
	var n int64
	db.Model(&models.CRMPipeline{}).Where("organization_id = ?", org.ID).Count(&n)
	assert.EqualValues(t, 0, n, "nothing committed")
}

// A new organization starts with the "Vendas" pipeline (CRM decision, 2026-12-08).
func TestSeedCRMPipelineForOrg_NewOrgGetsVendas(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanAll(t, db)
	org := testutil.CreateTestOrganization(t, db) // same seed the CreateOrganization handler runs
	var p models.CRMPipeline
	require.NoError(t, db.Where("organization_id = ?", org.ID).First(&p).Error)
	assert.Equal(t, "Vendas", p.Name)
	assert.True(t, p.IsDefault)
	assert.Len(t, crmStages(t, db, org.ID), 3)
}

// R4: names are unique per pipeline ignoring case, and kept as typed.
func TestCRMStageNames_UniqueIgnoringCase(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanAll(t, db)
	org := testutil.CreateTestOrganization(t, db)
	other := testutil.CreateTestOrganization(t, db)
	stages := crmStages(t, db, org.ID)
	newStage := func(orgID, pipelineID uuid.UUID, name string) error {
		return db.Create(&models.CRMStage{OrganizationID: orgID, PipelineID: pipelineID, Name: name, Color: "#000000", Position: 9}).Error
	}

	require.NoError(t, newStage(org.ID, stages[0].PipelineID, "Novo Lead"))
	assert.Error(t, newStage(org.ID, stages[0].PipelineID, "novo lead"), "same name, other case, same pipeline")
	assert.Error(t, newStage(org.ID, stages[0].PipelineID, "POTENCIAL"), "clashes with a seeded stage too")
	otherStages := crmStages(t, db, other.ID)
	assert.NoError(t, newStage(other.ID, otherStages[0].PipelineID, "novo lead"), "another pipeline may reuse it")

	var got models.CRMStage
	require.NoError(t, db.Where("organization_id = ? AND lower(name) = 'novo lead'", org.ID).First(&got).Error)
	assert.Equal(t, "Novo Lead", got.Name, "stored and shown as typed")

	// a soft-deleted stage frees its name
	require.NoError(t, db.Delete(&got).Error)
	assert.NoError(t, newStage(org.ID, stages[0].PipelineID, "NOVO LEAD"))
}

// R1: the database refuses an opportunity in a stage of another organization, whoever writes it.
func TestSalesOpportunityStage_CannotCrossOrganizations(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanAll(t, db)
	org := testutil.CreateTestOrganization(t, db)
	other := testutil.CreateTestOrganization(t, db)
	foreign := crmStages(t, db, other.ID)[0]
	opp := crmOpp(t, db, org.ID, models.SalesOpportunityStagePotencial, models.SalesOpportunityStatusAberta)

	err := db.Model(&models.SalesOpportunity{}).Where("id = ?", opp.ID).Update("stage_id", foreign.ID).Error
	require.Error(t, err)
	assert.Contains(t, err.Error(), "fk_sales_opp_crm_stage_org")

	own := crmStages(t, db, org.ID)[1]
	assert.NoError(t, db.Model(&models.SalesOpportunity{}).Where("id = ?", opp.ID).Update("stage_id", own.ID).Error)
}

// R1: data that already crosses organizations (possible only before the composite FK existed)
// stops the migration instead of being silently accepted; once fixed, the migration goes through.
func TestCRMCompositeFK_MigrationRefusesCrossOrgData(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanAll(t, db)
	org := testutil.CreateTestOrganization(t, db)
	other := testutil.CreateTestOrganization(t, db)
	opp := crmOpp(t, db, org.ID, models.SalesOpportunityStagePotencial, models.SalesOpportunityStatusAberta)
	own := crmStages(t, db, org.ID)[0]

	require.NoError(t, db.Exec(`ALTER TABLE sales_opportunities DROP CONSTRAINT fk_sales_opp_crm_stage_org`).Error)
	require.NoError(t, db.Exec(`UPDATE sales_opportunities SET stage_id = ? WHERE id = ?`, crmStages(t, db, other.ID)[0].ID, opp.ID).Error)

	err := database.CreateIndexes(db)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "stage of another organization")

	require.NoError(t, db.Exec(`UPDATE sales_opportunities SET stage_id = ? WHERE id = ?`, own.ID, opp.ID).Error)
	require.NoError(t, database.CreateIndexes(db))
	var n int64
	require.NoError(t, db.Raw(`SELECT count(*) FROM pg_constraint WHERE conname = 'fk_sales_opp_crm_stage_org'`).Scan(&n).Error)
	assert.EqualValues(t, 1, n, "composite FK back in place")
}
