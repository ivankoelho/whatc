package handlers

import (
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
)

func (a *App) NextOpportunityNumberForTest(orgID uuid.UUID, day time.Time) (string, error) {
	return a.nextOpportunityNumber(a.DB, orgID, day)
}

func (a *App) CreateOrRetriggerSalesOpportunityForTest(contact *models.Contact, sourceTransferID *uuid.UUID) (*models.SalesOpportunity, error) {
	opp, _, err := a.createOrRetriggerSalesOpportunity(contact, sourceTransferID, models.SalesOpportunityEventSourceSystem, "", nil, nil, nil)
	return opp, err
}

// SetOpportunitySuffixForTest swaps the random 4-digit draw; call the returned func to restore it.
func (a *App) SetOpportunitySuffixForTest(fn func() int) (restore func()) {
	old := opportunitySuffix
	opportunitySuffix = fn
	return func() { opportunitySuffix = old }
}
