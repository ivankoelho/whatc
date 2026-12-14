package models

import (
	"time"

	"github.com/google/uuid"
)

type SalesOpportunityStage string

const (
	SalesOpportunityStagePotencial      SalesOpportunityStage = "potencial"
	SalesOpportunityStageAbrirOrcamento SalesOpportunityStage = "abrir_orcamento"
	SalesOpportunityStageDirecionada    SalesOpportunityStage = "direcionada"
)

type SalesOpportunityStatus string

const (
	SalesOpportunityStatusAberta     SalesOpportunityStatus = "aberta"
	SalesOpportunityStatusConvertida SalesOpportunityStatus = "convertida"
	SalesOpportunityStatusPerdida    SalesOpportunityStatus = "perdida"
	SalesOpportunityStatusCancelada  SalesOpportunityStatus = "cancelada"
)

type SalesDirecionamento string

const (
	SalesDirecionamentoVisita   SalesDirecionamento = "visita"
	SalesDirecionamentoWhatsApp SalesDirecionamento = "whatsapp"
)

type SalesConversionSource string

const (
	SalesConversionSourceManual   SalesConversionSource = "manual"
	SalesConversionSourceXProcess SalesConversionSource = "xprocess"
)

// SalesLossReason is a closed list — validated in the handler, not just the DB.
type SalesLossReason string

const (
	SalesLossReasonClienteDesistiu    SalesLossReason = "cliente_desistiu"
	SalesLossReasonPreco              SalesLossReason = "preco"
	SalesLossReasonPrazo              SalesLossReason = "prazo"
	SalesLossReasonIndisponibilidade  SalesLossReason = "indisponibilidade"
	SalesLossReasonComprouConcorrente SalesLossReason = "comprou_concorrente"
	SalesLossReasonSemRetorno         SalesLossReason = "sem_retorno"
	SalesLossReasonProblemaComercial  SalesLossReason = "problema_comercial"
	SalesLossReasonOutro              SalesLossReason = "outro"
)

// ValidSalesLossReasons is the closed list, used by the handler to reject
// anything outside it with a 400 instead of trusting the request body.
var ValidSalesLossReasons = map[SalesLossReason]bool{
	SalesLossReasonClienteDesistiu:    true,
	SalesLossReasonPreco:              true,
	SalesLossReasonPrazo:              true,
	SalesLossReasonIndisponibilidade:  true,
	SalesLossReasonComprouConcorrente: true,
	SalesLossReasonSemRetorno:         true,
	SalesLossReasonProblemaComercial:  true,
	SalesLossReasonOutro:              true,
}

// SalesUnitOfMeasure is the unit an opportunity's quantities are expressed in.
// The list is closed and lives only here: the API validates against it and the
// CHECK constraint on sales_opportunities.unit_of_measure is generated from it
// (database/postgres.go), so adding a unit is one line below.
type SalesUnitOfMeasure string

const (
	SalesUnitUnidade SalesUnitOfMeasure = "UN"  // Unidade
	SalesUnitMetro   SalesUnitOfMeasure = "M"   // Metro
	SalesUnitMetro2  SalesUnitOfMeasure = "M2"  // Metro quadrado
	SalesUnitKg      SalesUnitOfMeasure = "KG"  // Quilograma
	SalesUnitPacote  SalesUnitOfMeasure = "PCT" // Pacote
	SalesUnitCaixa   SalesUnitOfMeasure = "CX"  // Caixa
)

// SalesUnitsOfMeasure is every valid unit, in display order.
var SalesUnitsOfMeasure = []SalesUnitOfMeasure{
	SalesUnitUnidade, SalesUnitMetro, SalesUnitMetro2, SalesUnitKg, SalesUnitPacote, SalesUnitCaixa,
}

// IsValid reports whether u is in the closed list.
func (u SalesUnitOfMeasure) IsValid() bool {
	for _, v := range SalesUnitsOfMeasure {
		if u == v {
			return true
		}
	}
	return false
}

type SalesOpportunityEventType string

const (
	SalesOpportunityEventOpened                SalesOpportunityEventType = "opened"
	SalesOpportunityEventStageChanged          SalesOpportunityEventType = "stage_changed"
	SalesOpportunityEventDirecionamentoChanged SalesOpportunityEventType = "direcionamento_changed"
	SalesOpportunityEventConverted             SalesOpportunityEventType = "converted"
	SalesOpportunityEventLost                  SalesOpportunityEventType = "lost"
	SalesOpportunityEventCancelled             SalesOpportunityEventType = "cancelled"
	SalesOpportunityEventRetriggered           SalesOpportunityEventType = "retriggered"
	// XProcessLinked: the discovery job linked an X2 order to an already converted
	// opportunity (the link row says why).
	SalesOpportunityEventXProcessLinked SalesOpportunityEventType = "xprocess_linked"
)

type SalesOpportunityEventSource string

const (
	SalesOpportunityEventSourceManual   SalesOpportunityEventSource = "manual"
	SalesOpportunityEventSourceXProcess SalesOpportunityEventSource = "xprocess"
	SalesOpportunityEventSourceSystem   SalesOpportunityEventSource = "system"
	// A deal moved because its stage was deleted (CRM etapa 4).
	SalesOpportunityEventSourceStageDeleted SalesOpportunityEventSource = "stage_deleted"
)

// SalesOpportunity is the funnel entry created automatically when a customer
// selects a chatbot button configured with create_opportunity: true. See
// docs/superpowers/specs/2026-09-17-central-vendas-funil-entrega1-design.md §4.
type SalesOpportunity struct {
	BaseModel
	OrganizationID uuid.UUID `gorm:"type:uuid;index;not null;uniqueIndex:idx_sales_opp_org_number" json:"organization_id"`

	// Unique per (organization_id, opportunity_number), not globally — two
	// orgs may repeat the same number on the same day (spec §4).
	OpportunityNumber string `gorm:"size:20;not null;uniqueIndex:idx_sales_opp_org_number" json:"opportunity_number"`

	ContactID uuid.UUID `gorm:"type:uuid;index;not null" json:"contact_id"`

	// Traceability only, same role as Occurrence.SourceTransferID.
	SourceTransferID *uuid.UUID `gorm:"type:uuid;index" json:"source_transfer_id,omitempty"`

	// Fixed at creation from Contact.AssignedUserID; reassigning the contact
	// later never moves this opportunity (spec §3).
	AssignedUserID *uuid.UUID `gorm:"type:uuid;index" json:"assigned_user_id,omitempty"`

	Stage SalesOpportunityStage `gorm:"size:20;not null;default:'potencial'" json:"stage"`
	// StageID is the CRM pipeline stage (crm_stages). The sales handlers write it together with Stage
	// (CRM etapa 3); a DB trigger still keeps it in step for any path that writes only the enum.
	StageID *uuid.UUID             `gorm:"type:uuid;index" json:"stage_id,omitempty"`
	Status  SalesOpportunityStatus `gorm:"size:20;not null;default:'aberta'" json:"status"`

	Interest       string   `gorm:"type:text" json:"interest,omitempty"`
	EstimatedValue *float64 `gorm:"type:numeric" json:"estimated_value,omitempty"`
	// Quantities are numeric(14,3): metres, m² and kg are fractional. 3 decimals is
	// the stored precision, and handlers reject finer input instead of rounding it.
	// estimated_* is the commercial expectation; realized_* is what actually
	// happened (X2 is the official source of realized_value when an order is
	// reconciled; realized_quantity is manual until X2 exposes the items).
	EstimatedQuantity *float64            `gorm:"type:numeric(14,3)" json:"estimated_quantity,omitempty"`
	UnitOfMeasure     *SalesUnitOfMeasure `gorm:"column:unit_of_measure;size:10" json:"unit_of_measure,omitempty"`
	RealizedValue     *float64            `gorm:"type:numeric" json:"realized_value,omitempty"`
	RealizedQuantity  *float64            `gorm:"type:numeric(14,3)" json:"realized_quantity,omitempty"`

	// The next thing to do about this lead (a call back, a quote to send) and when: what keeps a lead from going cold.
	// Free to edit while the opportunity is open; a task in the past is "overdue" on the board.
	NextTaskAt   *time.Time `json:"next_task_at,omitempty"`
	NextTaskNote string     `gorm:"size:200" json:"next_task_note,omitempty"`

	// Editable any time while status=aberta, in any stage — not itself a
	// transition. Required before entering "direcionada" (spec §5).
	Direcionamento *SalesDirecionamento `gorm:"size:20" json:"direcionamento,omitempty"`

	// XProcessNumPedido/XProcessDocumento always mirror the CURRENT (open,
	// or latest if all resolved) SalesOpportunityXProcessLink — a read
	// convenience; the link table is the source of truth and the only
	// place a full history is kept (design §4, §6).
	// column: explicit on both — GORM's default namer produces
	// "x_process_num_pedido"/"x_process_documento" (verified against
	// gorm.io/gorm/schema.NamingStrategy), not "xprocess_...". Same reason
	// User.XProcessSellerCode already carries an explicit column tag; match
	// it here instead of letting AutoMigrate create yet another
	// differently-named column for the same "xprocess" concept.
	// InvoiceNumber (NF) and OrderNumber are typed by the agent on a converted
	// sale, both optional. OrderNumber is free text, separate from
	// XProcessNumPedido, which only mirrors the X2 link.
	InvoiceNumber string `gorm:"size:60" json:"invoice_number,omitempty"`
	OrderNumber   string `gorm:"size:60" json:"order_number,omitempty"`

	XProcessNumPedido *string `gorm:"column:xprocess_num_pedido;size:20" json:"xprocess_num_pedido,omitempty"`
	XProcessDocumento *string `gorm:"column:xprocess_documento;size:14" json:"xprocess_documento,omitempty"`

	ConversionSource *SalesConversionSource `gorm:"size:20" json:"conversion_source,omitempty"`
	LossReason       *SalesLossReason       `gorm:"size:30" json:"loss_reason,omitempty"`
	LossNotes        string                 `gorm:"type:text" json:"loss_notes,omitempty"`

	OpenedAt time.Time `gorm:"autoCreateTime" json:"opened_at"`
	// Entry into the current stage — base of the 7-day SLA (spec §6).
	StageChangedAt time.Time  `gorm:"not null" json:"stage_changed_at"`
	ConvertedAt    *time.Time `json:"converted_at,omitempty"`
	LostAt         *time.Time `json:"lost_at,omitempty"`
	CancelledAt    *time.Time `json:"cancelled_at,omitempty"` // Entrega 2 only

	// SLA — mirrors Occurrence.SLA breach fields for the widget/board badge.
	SLABreached   bool       `gorm:"default:false" json:"sla_breached"`
	SLABreachedAt *time.Time `json:"sla_breached_at,omitempty"`

	// CreatedByAI marks an opportunity the AI agent opened after qualifying the customer (as opposed to a person).
	CreatedByAI bool `gorm:"column:created_by_ai;not null;default:false" json:"created_by_ai"`

	Contact      *Contact `gorm:"foreignKey:ContactID" json:"contact,omitempty"`
	AssignedUser *User    `gorm:"foreignKey:AssignedUserID" json:"assigned_user,omitempty"`

	// Read-only context the board shows on the card, filled by the list and detail handlers (never stored here).
	AdOrigin *OpportunityAdOrigin `gorm:"-" json:"ad_origin,omitempty"`
	Meeting  *OpportunityMeeting  `gorm:"-" json:"meeting,omitempty"`
}

// OpportunityAdOrigin is the Meta ad that first brought the customer of an opportunity.
type OpportunityAdOrigin struct {
	Headline string `json:"headline,omitempty"`
	SourceID string `json:"source_id,omitempty"`
	Clicks   int    `json:"clicks"`
}

// OpportunityMeeting is the customer's next booked meeting (made by the AI agent in the organization's calendar).
type OpportunityMeeting struct {
	Start    time.Time `json:"start"`
	Location string    `json:"location,omitempty"`
}

func (SalesOpportunity) TableName() string { return "sales_opportunities" }

type SalesOpportunityEvent struct {
	BaseModel
	OrganizationID     uuid.UUID                 `gorm:"type:uuid;index;not null" json:"organization_id"`
	SalesOpportunityID uuid.UUID                 `gorm:"type:uuid;index;not null" json:"sales_opportunity_id"`
	Type               SalesOpportunityEventType `gorm:"size:30;not null" json:"type"`
	FromStage          *SalesOpportunityStage    `gorm:"size:20" json:"from_stage,omitempty"`
	ToStage            *SalesOpportunityStage    `gorm:"size:20" json:"to_stage,omitempty"`
	// CRM stage ids and the stage name at the time of the event: renaming or deleting a
	// stage never rewrites history. A DB trigger fills the ids from the legacy fields when absent, and the
	// names from the ids.
	FromStageID   *uuid.UUID                  `gorm:"type:uuid" json:"from_stage_id,omitempty"`
	ToStageID     *uuid.UUID                  `gorm:"type:uuid" json:"to_stage_id,omitempty"`
	FromStageName *string                     `gorm:"size:100" json:"from_stage_name,omitempty"`
	ToStageName   *string                     `gorm:"size:100" json:"to_stage_name,omitempty"`
	Source        SalesOpportunityEventSource `gorm:"size:20;not null" json:"source"`
	CreatedByID   *uuid.UUID                  `gorm:"type:uuid" json:"created_by_id,omitempty"` // nil = system

	CreatedBy *User `gorm:"foreignKey:CreatedByID" json:"created_by,omitempty"`
}

func (SalesOpportunityEvent) TableName() string { return "sales_opportunity_events" }

// SalesOpportunityCounter counts the opportunities numbered per org and day.
// The number's suffix is random (OPP-YYYYMMDD-NNNN), so this row no longer
// supplies it: bumping it locks the org's day while a free suffix is drawn,
// and LastSeq caps how many of the 10,000 suffixes a day may use.
type SalesOpportunityCounter struct {
	OrganizationID uuid.UUID `gorm:"type:uuid;primaryKey" json:"organization_id"`
	Day            string    `gorm:"size:8;primaryKey" json:"day"`
	LastSeq        int       `gorm:"not null;default:0" json:"last_seq"`
}

func (SalesOpportunityCounter) TableName() string { return "sales_opportunity_counters" }

// SalesTaskAlert tells a seller that the next task of one of their open opportunities is overdue. One per
// (opportunity, seller, due time): rescheduling the task gives a new alert, and a seller who takes the
// opportunity over gets their own.
type SalesTaskAlert struct {
	BaseModel
	OrganizationID     uuid.UUID  `gorm:"type:uuid;index;not null" json:"organization_id"`
	UserID             uuid.UUID  `gorm:"type:uuid;not null;uniqueIndex:idx_sales_task_alert_once,priority:2;index:idx_sales_task_alert_user,priority:1" json:"user_id"`
	SalesOpportunityID uuid.UUID  `gorm:"type:uuid;not null;uniqueIndex:idx_sales_task_alert_once,priority:1" json:"sales_opportunity_id"`
	TaskAt             time.Time  `gorm:"not null;uniqueIndex:idx_sales_task_alert_once,priority:3" json:"task_at"`
	SeenAt             *time.Time `json:"seen_at,omitempty"`
	DismissedAt        *time.Time `gorm:"index:idx_sales_task_alert_user,priority:2" json:"dismissed_at,omitempty"`
}

func (SalesTaskAlert) TableName() string { return "sales_task_alerts" }
