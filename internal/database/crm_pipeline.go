package database

import (
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// CRM pipeline schema (spec 2026-12-07-crm-pipeline-etapas §3). Part of getIndexes(), so the
// server migration and the tests' CreateIndexes both get it. Every statement is idempotent.
//
// The two triggers keep stage_id and the events' stage ids/names in step with the legacy
// `stage` enum while the sales handlers still write only the enum (plano, etapa 1). They fill a
// column only when the writer did not: once the handlers write stage_id (etapa 3) they are inert.
// ponytail: drop both triggers together with the enum column, after a cycle in production.
func crmPipelineSchema() []string {
	return []string{
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_crm_pipeline_org_default ON crm_pipelines (organization_id) WHERE is_default AND deleted_at IS NULL`,
		// Stage names are unique per pipeline ignoring case ("Novo" and "novo" cannot coexist);
		// the name is stored and shown as typed.
		`DROP INDEX IF EXISTS idx_crm_stage_pipeline_name`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_crm_stage_pipeline_lname ON crm_stages (pipeline_id, lower(name)) WHERE deleted_at IS NULL`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_crm_stage_pipeline_legacy ON crm_stages (pipeline_id, legacy_key) WHERE legacy_key IS NOT NULL AND deleted_at IS NULL`,
		// crm_stages.pipeline_id -> crm_pipelines is GORM's fk_crm_pipelines_stages (CRMPipeline.Stages).
		// fk_crm_stages_pipeline duplicated it in the first cut of etapa 1; drop it where it was created.
		`ALTER TABLE crm_stages DROP CONSTRAINT IF EXISTS fk_crm_stages_pipeline`,
		// An opportunity can only sit in a stage of its own organization: the database enforces it
		// with a composite FK, so a handler bug cannot cross organizations. The check before it
		// refuses to migrate (and stops the boot) if existing data already crosses them.
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_crm_stage_org_id ON crm_stages (organization_id, id)`,
		`DO $$ BEGIN
			IF EXISTS (SELECT 1 FROM sales_opportunities o JOIN crm_stages s ON s.id = o.stage_id
			           WHERE s.organization_id <> o.organization_id) THEN
				RAISE EXCEPTION 'crm: sales_opportunities.stage_id points to a stage of another organization';
			END IF;
			ALTER TABLE sales_opportunities DROP CONSTRAINT IF EXISTS fk_sales_opp_crm_stage;
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'fk_sales_opp_crm_stage_org') THEN
				ALTER TABLE sales_opportunities ADD CONSTRAINT fk_sales_opp_crm_stage_org
					FOREIGN KEY (organization_id, stage_id) REFERENCES crm_stages (organization_id, id);
			END IF;
		END $$`,
		`CREATE OR REPLACE FUNCTION crm_legacy_stage_id(org uuid, key text) RETURNS uuid AS $$
			SELECT s.id FROM crm_stages s JOIN crm_pipelines p ON p.id = s.pipeline_id
			WHERE s.organization_id = org AND s.legacy_key = key AND p.is_default
			  AND s.deleted_at IS NULL AND p.deleted_at IS NULL
			LIMIT 1
		$$ LANGUAGE sql STABLE`,
		`CREATE OR REPLACE FUNCTION crm_sync_opportunity_stage() RETURNS trigger AS $$
		BEGIN
			IF (TG_OP = 'INSERT' AND NEW.stage_id IS NULL)
			   OR (TG_OP = 'UPDATE' AND NEW.stage IS DISTINCT FROM OLD.stage AND NEW.stage_id IS NOT DISTINCT FROM OLD.stage_id) THEN
				NEW.stage_id := COALESCE(crm_legacy_stage_id(NEW.organization_id, NEW.stage), NEW.stage_id);
			END IF;
			RETURN NEW;
		END $$ LANGUAGE plpgsql`,
		`DROP TRIGGER IF EXISTS trg_crm_sync_opportunity_stage ON sales_opportunities`,
		`CREATE TRIGGER trg_crm_sync_opportunity_stage BEFORE INSERT OR UPDATE ON sales_opportunities
			FOR EACH ROW EXECUTE FUNCTION crm_sync_opportunity_stage()`,
		`CREATE OR REPLACE FUNCTION crm_sync_event_stage() RETURNS trigger AS $$
		BEGIN
			IF NEW.from_stage IS NOT NULL AND NEW.from_stage_id IS NULL THEN
				NEW.from_stage_id := crm_legacy_stage_id(NEW.organization_id, NEW.from_stage);
			END IF;
			IF NEW.to_stage IS NOT NULL AND NEW.to_stage_id IS NULL THEN
				NEW.to_stage_id := crm_legacy_stage_id(NEW.organization_id, NEW.to_stage);
			END IF;
			IF NEW.from_stage_id IS NOT NULL AND NEW.from_stage_name IS NULL THEN
				NEW.from_stage_name := (SELECT name FROM crm_stages WHERE id = NEW.from_stage_id);
			END IF;
			IF NEW.to_stage_id IS NOT NULL AND NEW.to_stage_name IS NULL THEN
				NEW.to_stage_name := (SELECT name FROM crm_stages WHERE id = NEW.to_stage_id);
			END IF;
			RETURN NEW;
		END $$ LANGUAGE plpgsql`,
		`DROP TRIGGER IF EXISTS trg_crm_sync_event_stage ON sales_opportunity_events`,
		`CREATE TRIGGER trg_crm_sync_event_stage BEFORE INSERT ON sales_opportunity_events
			FOR EACH ROW EXECUTE FUNCTION crm_sync_event_stage()`,
	}
}

// seedCRMPipelineSQL creates the default pipeline and its three legacy stages for every
// organization matching orgFilter that lacks one. Colors match SalesOpportunityBoard.vue.
// "Direcionada" carries the two rules tied to it today; the org switches still gate them.
const seedCRMPipelineSQL = `
WITH new_pipelines AS (
	INSERT INTO crm_pipelines (id, organization_id, name, is_default, created_at, updated_at)
	SELECT gen_random_uuid(), o.id, 'Vendas', true, now(), now()
	FROM organizations o
	WHERE %s
	ON CONFLICT (organization_id) WHERE is_default AND deleted_at IS NULL DO NOTHING
	RETURNING id, organization_id
)
INSERT INTO crm_stages (id, organization_id, pipeline_id, name, color, position, requires_direcionamento, sla_days, legacy_key, created_at, updated_at)
SELECT gen_random_uuid(), p.organization_id, p.id, v.name, v.color, v.position, v.req, v.sla, v.key, now(), now()
FROM new_pipelines p
CROSS JOIN (VALUES
	('Potencial',       '#0ea5e9', 0, false, NULL::int, 'potencial'),
	('Abrir orçamento', '#f59e0b', 1, false, NULL::int, 'abrir_orcamento'),
	('Direcionada',     '#6366f1', 2, true,  7,         'direcionada')
) AS v(name, color, position, req, sla, key)`

// SeedCRMPipelineForOrg gives a new organization its default pipeline. No-op if it has one.
func SeedCRMPipelineForOrg(db *gorm.DB, orgID uuid.UUID) error {
	return db.Exec(fmt.Sprintf(seedCRMPipelineSQL, "o.id = ?"), orgID).Error
}

// EnsureCRMPipelines seeds the default pipeline for every live organization, and for a soft-deleted
// one only if it has opportunities (so none is left without a stage), and backfills stage_id and the
// events' stage ids/names from the legacy enum. Idempotent: it only fills what is NULL.
// Fails, rolling everything back, if any opportunity is still without stage_id afterwards.
func EnsureCRMPipelines(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// Two boots migrating at once must not race on the backfill.
		if err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtext('crm_pipelines_backfill'))`).Error; err != nil {
			return err
		}
		if err := tx.Exec(fmt.Sprintf(seedCRMPipelineSQL,
			"o.deleted_at IS NULL OR EXISTS (SELECT 1 FROM sales_opportunities s WHERE s.organization_id = o.id)")).Error; err != nil {
			return fmt.Errorf("seed crm pipelines: %w", err)
		}
		if err := tx.Exec(`UPDATE sales_opportunities SET stage_id = crm_legacy_stage_id(organization_id, stage)
			WHERE stage_id IS NULL`).Error; err != nil {
			return fmt.Errorf("backfill sales_opportunities.stage_id: %w", err)
		}
		if err := tx.Exec(`UPDATE sales_opportunity_events e SET
				from_stage_id = COALESCE(e.from_stage_id, crm_legacy_stage_id(e.organization_id, e.from_stage)),
				to_stage_id   = COALESCE(e.to_stage_id,   crm_legacy_stage_id(e.organization_id, e.to_stage))
			WHERE (e.from_stage IS NOT NULL AND e.from_stage_id IS NULL) OR (e.to_stage IS NOT NULL AND e.to_stage_id IS NULL)`).Error; err != nil {
			return fmt.Errorf("backfill event stage ids: %w", err)
		}
		if err := tx.Exec(`UPDATE sales_opportunity_events e SET
				from_stage_name = COALESCE(e.from_stage_name, (SELECT name FROM crm_stages WHERE id = e.from_stage_id)),
				to_stage_name   = COALESCE(e.to_stage_name,   (SELECT name FROM crm_stages WHERE id = e.to_stage_id))
			WHERE (e.from_stage_id IS NOT NULL AND e.from_stage_name IS NULL) OR (e.to_stage_id IS NOT NULL AND e.to_stage_name IS NULL)`).Error; err != nil {
			return fmt.Errorf("backfill event stage names: %w", err)
		}
		var missing int64
		if err := tx.Raw(`SELECT count(*) FROM sales_opportunities WHERE stage_id IS NULL`).Scan(&missing).Error; err != nil {
			return err
		}
		if missing > 0 {
			return fmt.Errorf("crm backfill: %d sales opportunities still without stage_id (unknown legacy stage?)", missing)
		}
		return nil
	})
}
