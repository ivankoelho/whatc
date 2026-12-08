package handlers

import (
	"testing"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestExecChatButtons_CreateOpportunityFlagOpensOpportunity verifies that
// picking a button configured with create_opportunity: true opens a sales
// funnel entry for the contact (spec §5).
func TestExecChatButtons_CreateOpportunityFlagOpensOpportunity(t *testing.T) {
	app, org, account, contact, session := newGraphTestFixtures(t)

	flow := &models.ChatbotFlow{
		BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: org.ID,
		WhatsAppAccount: account.Name, Name: "menu-opportunity", IsEnabled: true,
		Graph: models.JSONB{
			"version": 2, "entry_node": "b1",
			"nodes": []any{
				map[string]any{"id": "b1", "type": "buttons", "label": "menu",
					"config": map[string]any{"body": "O que deseja?",
						"buttons": []any{
							map[string]any{"id": "realizar_pedido", "title": "Realizar pedido", "create_opportunity": true},
							map[string]any{"id": "acompanhar_pedido", "title": "Acompanhar pedido"},
						}}},
				map[string]any{"id": "e1", "type": "end", "label": "done"},
			},
			"edges": []any{
				map[string]any{"from": "b1", "to": "e1", "condition": "button:realizar_pedido"},
				map[string]any{"from": "b1", "to": "e1", "condition": "button:acompanhar_pedido"},
			},
		},
	}
	require.NoError(t, app.DB.Create(flow).Error)

	require.NoError(t, app.runChatGraph(account, contact, session, flow, "start", "", nil))           // park at b1
	require.NoError(t, app.runChatGraph(account, contact, session, flow, "", "realizar_pedido", nil)) // pick flagged button

	var opp models.SalesOpportunity
	require.NoError(t, app.DB.Where("contact_id = ?", contact.ID).First(&opp).Error)
	assert.Equal(t, models.SalesOpportunityStagePotencial, opp.Stage)
	// CRM etapa 1: the chatbot path also gets its stage_id from the trigger.
	var first models.CRMStage
	require.NoError(t, app.DB.Where("organization_id = ? AND position = 0", org.ID).First(&first).Error)
	require.NotNil(t, opp.StageID)
	assert.Equal(t, first.ID, *opp.StageID)
}

// CRM etapa 3: the chatbot opens the opportunity in the pipeline's first stage, whatever it is, not in the stage
// mapped from the "potencial" enum.
func TestExecChatButtons_CreateOpportunityUsesPipelineFirstStage(t *testing.T) {
	app, org, account, contact, session := newGraphTestFixtures(t)
	var potencial models.CRMStage
	require.NoError(t, app.DB.Where("organization_id = ? AND position = 0", org.ID).First(&potencial).Error)
	triagem := models.CRMStage{BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: org.ID,
		PipelineID: potencial.PipelineID, Name: "Triagem", Color: "#10b981", Position: -1}
	require.NoError(t, app.DB.Create(&triagem).Error)

	flow := &models.ChatbotFlow{
		BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: org.ID,
		WhatsAppAccount: account.Name, Name: "menu-opportunity-first-stage", IsEnabled: true,
		Graph: models.JSONB{
			"version": 2, "entry_node": "b1",
			"nodes": []any{
				map[string]any{"id": "b1", "type": "buttons", "label": "menu",
					"config": map[string]any{"body": "O que deseja?",
						"buttons": []any{map[string]any{"id": "realizar_pedido", "title": "Realizar pedido", "create_opportunity": true}}}},
				map[string]any{"id": "e1", "type": "end", "label": "done"},
			},
			"edges": []any{map[string]any{"from": "b1", "to": "e1", "condition": "button:realizar_pedido"}},
		},
	}
	require.NoError(t, app.DB.Create(flow).Error)
	require.NoError(t, app.runChatGraph(account, contact, session, flow, "start", "", nil))
	require.NoError(t, app.runChatGraph(account, contact, session, flow, "", "realizar_pedido", nil))

	var opp models.SalesOpportunity
	require.NoError(t, app.DB.Where("contact_id = ?", contact.ID).First(&opp).Error)
	require.NotNil(t, opp.StageID)
	assert.Equal(t, triagem.ID, *opp.StageID)
	assert.Equal(t, models.SalesOpportunityStagePotencial, opp.Stage, "the enum is still written for the old screens")
}

// TestExecChatButtons_CreateOpportunityStillFiresWhenTeamIDInvalid verifies
// that create_opportunity: true still opens a sales funnel entry even when
// the same button's team_id fails to resolve (foreign-org id here, mirroring
// TestExecChatButtons_UnknownTeamIDLeavesContactTeamNil) — the two fields are
// independent, and the team_id early-exit must not skip create_opportunity.
func TestExecChatButtons_CreateOpportunityStillFiresWhenTeamIDInvalid(t *testing.T) {
	app, org, account, contact, session := newGraphTestFixtures(t)

	otherOrg := &models.Organization{
		BaseModel: models.BaseModel{ID: uuid.New()},
		Name:      "other-org",
		Slug:      "other-org-" + uuid.New().String()[:8],
	}
	require.NoError(t, app.DB.Create(otherOrg).Error)
	foreignTeam := &models.Team{
		BaseModel:      models.BaseModel{ID: uuid.New()},
		OrganizationID: otherOrg.ID,
		Name:           "Foreign Team",
		IsActive:       true,
	}
	require.NoError(t, app.DB.Create(foreignTeam).Error)

	flow := &models.ChatbotFlow{
		BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: org.ID,
		WhatsAppAccount: account.Name, Name: "menu-opportunity-bad-team", IsEnabled: true,
		Graph: models.JSONB{
			"version": 2, "entry_node": "b1",
			"nodes": []any{
				map[string]any{"id": "b1", "type": "buttons", "label": "menu",
					"config": map[string]any{"body": "O que deseja?",
						"buttons": []any{
							map[string]any{"id": "realizar_pedido", "title": "Realizar pedido",
								"team_id": foreignTeam.ID.String(), "create_opportunity": true},
						}}},
				map[string]any{"id": "e1", "type": "end", "label": "done"},
			},
			"edges": []any{
				map[string]any{"from": "b1", "to": "e1", "condition": "button:realizar_pedido"},
			},
		},
	}
	require.NoError(t, app.DB.Create(flow).Error)

	require.NoError(t, app.runChatGraph(account, contact, session, flow, "start", "", nil))           // park at b1
	require.NoError(t, app.runChatGraph(account, contact, session, flow, "", "realizar_pedido", nil)) // pick flagged button with bad team_id

	var opp models.SalesOpportunity
	require.NoError(t, app.DB.Where("contact_id = ?", contact.ID).First(&opp).Error)
	assert.Equal(t, models.SalesOpportunityStagePotencial, opp.Stage)

	var fresh models.Contact
	require.NoError(t, app.DB.First(&fresh, "id = ?", contact.ID).Error)
	assert.Nil(t, fresh.TeamID, "a team_id from another organization must not be written to Contact.TeamID")
}

// TestExecChatButtons_NoCreateOpportunityFlagDoesNothing verifies that a
// button click with no create_opportunity flag never touches the sales
// funnel.
func TestExecChatButtons_NoCreateOpportunityFlagDoesNothing(t *testing.T) {
	app, org, account, contact, session := newGraphTestFixtures(t)

	flow := &models.ChatbotFlow{
		BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: org.ID,
		WhatsAppAccount: account.Name, Name: "menu-no-opportunity", IsEnabled: true,
		Graph: models.JSONB{
			"version": 2, "entry_node": "b1",
			"nodes": []any{
				map[string]any{"id": "b1", "type": "buttons", "label": "menu",
					"config": map[string]any{"body": "O que deseja?",
						"buttons": []any{map[string]any{"id": "acompanhar_pedido", "title": "Acompanhar pedido"}}}},
				map[string]any{"id": "e1", "type": "end", "label": "done"},
			},
			"edges": []any{
				map[string]any{"from": "b1", "to": "e1", "condition": "button:acompanhar_pedido"},
			},
		},
	}
	require.NoError(t, app.DB.Create(flow).Error)

	require.NoError(t, app.runChatGraph(account, contact, session, flow, "start", "", nil))
	require.NoError(t, app.runChatGraph(account, contact, session, flow, "", "acompanhar_pedido", nil))

	var count int64
	require.NoError(t, app.DB.Model(&models.SalesOpportunity{}).Where("contact_id = ?", contact.ID).Count(&count).Error)
	assert.EqualValues(t, 0, count)
}
