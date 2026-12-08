package handlers

import (
	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"gorm.io/gorm"
)

// pipelineStages returns a pipeline's live stages in board order.
func pipelineStages(db *gorm.DB, orgID, pipelineID uuid.UUID) ([]models.CRMStage, error) {
	var stages []models.CRMStage
	err := db.Where("organization_id = ? AND pipeline_id = ?", orgID, pipelineID).
		Order("position, created_at").Find(&stages).Error
	return stages, err
}

// defaultPipelineStages returns the organization's default pipeline stages in board order.
func defaultPipelineStages(db *gorm.DB, orgID uuid.UUID) ([]models.CRMStage, error) {
	var p models.CRMPipeline
	if err := db.Where("organization_id = ? AND is_default", orgID).First(&p).Error; err != nil {
		return nil, err
	}
	return pipelineStages(db, orgID, p.ID)
}

// legacyStageFor is the old enum written alongside stage_id, so screens that still read the enum keep a sensible
// value: the stage's own legacy key, else the nearest legacy stage to its left, else potencial.
func legacyStageFor(stages []models.CRMStage, stageID uuid.UUID) models.SalesOpportunityStage {
	enum := models.SalesOpportunityStagePotencial
	for _, s := range stages {
		if s.LegacyKey != nil {
			enum = *s.LegacyKey
		}
		if s.ID == stageID {
			break
		}
	}
	return enum
}
