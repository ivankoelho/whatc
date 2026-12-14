package handlers_test

import (
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// OPP-AAAAMMDD-NNNN: the date, then 4 random digits (not a daily sequence, so
// two deals from different days never both read "...-0001").
func TestSalesOpportunityProtocol_Format(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	day := time.Date(2026, 9, 17, 10, 0, 0, 0, time.UTC)

	got, err := app.NextOpportunityNumberForTest(org.ID, day)
	require.NoError(t, err)
	assert.Regexp(t, regexp.MustCompile(`^OPP-20260917-\d{4}$`), got)
}

// A drawn suffix already used by the org that day is drawn again.
func TestSalesOpportunityProtocol_RedrawsATakenNumber(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	contact := testutil.CreateTestContact(t, app.DB, org.ID)
	day := time.Date(2026, 9, 17, 10, 0, 0, 0, time.UTC)

	require.NoError(t, app.DB.Create(&models.SalesOpportunity{
		BaseModel:         models.BaseModel{ID: uuid.New()},
		OrganizationID:    org.ID, ContactID: contact.ID, OpportunityNumber: "OPP-20260917-1234",
		Stage:             models.SalesOpportunityStagePotencial, Status: models.SalesOpportunityStatusConvertida,
		StageChangedAt:    time.Now(),
	}).Error)

	draws := []int{1234, 42}
	restore := app.SetOpportunitySuffixForTest(func() int { d := draws[0]; draws = draws[1:]; return d })
	defer restore()

	got, err := app.NextOpportunityNumberForTest(org.ID, day)
	require.NoError(t, err)
	assert.Equal(t, "OPP-20260917-0042", got)
}

// GATE: concurrent creations in one org and day never share a number.
func TestSalesOpportunityProtocol_UniqueUnderConcurrency(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)

	const n = 30
	contacts := make([]*models.Contact, n)
	for i := range contacts {
		contacts[i] = testutil.CreateTestContact(t, app.DB, org.ID)
	}
	var wg sync.WaitGroup
	opps := make([]*models.SalesOpportunity, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			opps[idx], errs[idx] = app.CreateOrRetriggerSalesOpportunityForTest(contacts[idx], nil)
		}(i)
	}
	wg.Wait()

	seen := map[string]bool{}
	for i, err := range errs {
		require.NoError(t, err, "chamada %d falhou", i)
		assert.False(t, seen[opps[i].OpportunityNumber], "número duplicado: %s", opps[i].OpportunityNumber)
		seen[opps[i].OpportunityNumber] = true
	}
}
