package models

import "github.com/google/uuid"

// CRMPipeline is a sales funnel. One "Padrão" per organization for now; the
// table already allows more (spec 2026-12-07-crm-pipeline-etapas §3).
type CRMPipeline struct {
	BaseModel
	OrganizationID uuid.UUID `gorm:"type:uuid;index;not null" json:"organization_id"`
	Name           string    `gorm:"size:100;not null" json:"name"`
	IsDefault      bool      `gorm:"not null;default:false" json:"is_default"`

	Stages []CRMStage `gorm:"foreignKey:PipelineID" json:"stages,omitempty"`
}

func (CRMPipeline) TableName() string { return "crm_pipelines" }

// CRMStage is one editable column of a pipeline. Won/lost are not stages:
// they stay SalesOpportunity.Status.
type CRMStage struct {
	BaseModel
	OrganizationID uuid.UUID `gorm:"type:uuid;index;not null" json:"organization_id"`
	PipelineID     uuid.UUID `gorm:"type:uuid;index;not null" json:"pipeline_id"`
	Name           string    `gorm:"size:100;not null" json:"name"`
	Color          string    `gorm:"size:9;not null" json:"color"`
	Position       int       `gorm:"not null" json:"position"`
	// Where the rules tied to "Direcionada" apply. The org-level switches
	// (sales_direcionamento_enabled, SLA.SalesOpportunityEnabled) still gate them.
	RequiresDirecionamento bool `gorm:"not null;default:false" json:"requires_direcionamento"`
	SLADays                *int `gorm:"column:sla_days" json:"sla_days,omitempty"`
	// The old enum value this stage stands for; nil for user-created stages.
	LegacyKey *SalesOpportunityStage `gorm:"size:32" json:"legacy_key,omitempty"`
}

func (CRMStage) TableName() string { return "crm_stages" }
