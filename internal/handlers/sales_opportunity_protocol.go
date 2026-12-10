package handlers

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// opportunitySuffix draws the 4 random digits of an opportunity number.
// A var so tests can make the draw deterministic.
var opportunitySuffix = func() int {
	n, err := rand.Int(rand.Reader, big.NewInt(10000))
	if err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	return int(n.Int64())
}

// nextOpportunityNumber returns OPP-YYYYMMDD-NNNN for the organisation and
// day, NNNN being 4 random digits not yet used by that org on that day.
// MUST run inside the same transaction as the opportunity insert: the
// per-day counter row is bumped first only to lock it, so concurrent creations
// of the same org and day queue here and the "is it taken?" check below cannot
// race (see nextProtocolNumber in occurrence_protocol.go).
func (a *App) nextOpportunityNumber(tx *gorm.DB, orgID uuid.UUID, day time.Time) (string, error) {
	dayKey := day.Format("20060102")

	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).
		Create(&models.SalesOpportunityCounter{
			OrganizationID: orgID,
			Day:            dayKey,
			LastSeq:        0,
		}).Error; err != nil {
		return "", err
	}

	var seq int
	row := tx.Raw(`UPDATE sales_opportunity_counters
		SET last_seq = last_seq + 1
		WHERE organization_id = ? AND day = ?
		RETURNING last_seq`, orgID, dayKey).Row()
	if err := row.Scan(&seq); err != nil {
		return "", err
	}
	// ponytail: 10,000 numbers per org per day; past ~half of that the redraws pile up. Widen the suffix if a day ever gets close.
	if seq > 9000 {
		return "", fmt.Errorf("opportunity numbers for %s are nearly exhausted (%d used)", dayKey, seq-1)
	}

	for {
		number := fmt.Sprintf("OPP-%s-%04d", dayKey, opportunitySuffix())
		var taken int64
		if err := tx.Model(&models.SalesOpportunity{}).Unscoped().
			Where("organization_id = ? AND opportunity_number = ?", orgID, number).
			Count(&taken).Error; err != nil {
			return "", err
		}
		if taken == 0 {
			return number, nil
		}
	}
}
