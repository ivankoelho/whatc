package database

import (
	"fmt"

	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/zerodha/logf"
	"gorm.io/gorm"
)

// BackfillCRMStagePermissions distributes the CRM pipeline permissions (crm.stages, crm.pipelines) to the roles
// of organizations that existed before them. FixSystemRolePermissions skips any role that already has
// permissions, so a new resource never reaches an existing installation that way (same reason as
// BackfillSalesOpportunityPermissions).
//
// Rules, mirroring SystemRolePermissions and the commercial presets:
//   - crm.stages:read         ← sales_opportunities:read (who works the funnel sees how it is configured)
//   - crm.stages:write/delete ← sales_opportunities:read AND settings.general:write (the manager and the admin;
//     supervisors and sellers do not manage stages)
//   - crm.pipelines:write     ← the system "admin" role only
//
// Purely additive: never revokes. Idempotent per organization: an organization where any live role already
// holds any crm.* permission is skipped whole, so an admin who later revokes one is not re-granted at boot.
// The two commercial presets (gerente_comercial, consulta_comercial) are left out of that guard: they are seeded
// with crm.* by RunMigrationWithProgress, which runs before the backfills.
// The guard lives inside the single INSERT, so the statement's snapshot does not see its own rows.
func BackfillCRMStagePermissions(db *gorm.DB, lo logf.Logger) error {
	var seeded int64
	if err := db.Model(&models.Permission{}).
		Where("resource IN ?", []string{models.ResourceCRMStages, models.ResourceCRMPipelines}).
		Count(&seeded).Error; err != nil {
		return fmt.Errorf("failed to count CRM stage permissions: %w", err)
	}
	if seeded < 4 {
		lo.Warn("CRM stage permissions backfill: permissions not seeded yet, did nothing")
		return nil
	}

	res := db.Exec(`
		WITH pending AS (
			SELECT o.id FROM organizations o
			WHERE NOT EXISTS (
				SELECT 1 FROM custom_roles r
				JOIN role_permissions rp ON rp.custom_role_id = r.id
				JOIN permissions p ON p.id = rp.permission_id
				WHERE r.organization_id = o.id AND r.deleted_at IS NULL
				  AND p.resource IN ('crm.stages', 'crm.pipelines')
				  -- the two commercial presets are born with crm.* and are seeded at boot BEFORE this
				  -- backfill runs: counting them would skip every existing organization whole.
				  AND r.profile_key IS DISTINCT FROM 'gerente_comercial'
				  AND r.profile_key IS DISTINCT FROM 'consulta_comercial')
		),
		has AS (
			SELECT r.id AS role_id, r.is_system, r.name,
				bool_or(p.resource = 'sales_opportunities' AND p.action = 'read') AS sales_read,
				bool_or(p.resource = 'settings.general' AND p.action = 'write') AS settings_write
			FROM custom_roles r
			JOIN pending ON pending.id = r.organization_id
			JOIN role_permissions rp ON rp.custom_role_id = r.id
			JOIN permissions p ON p.id = rp.permission_id
			WHERE r.deleted_at IS NULL
			GROUP BY r.id, r.is_system, r.name
		),
		grants AS (
			SELECT role_id, 'crm.stages' AS res, 'read' AS act FROM has WHERE sales_read
			UNION ALL SELECT role_id, 'crm.stages', 'write'  FROM has WHERE sales_read AND settings_write
			UNION ALL SELECT role_id, 'crm.stages', 'delete' FROM has WHERE sales_read AND settings_write
			UNION ALL SELECT role_id, 'crm.pipelines', 'write' FROM has WHERE is_system AND name = 'admin'
		)
		INSERT INTO role_permissions (custom_role_id, permission_id)
		SELECT g.role_id, p.id FROM grants g
		JOIN permissions p ON p.resource = g.res AND p.action = g.act
		ON CONFLICT (custom_role_id, permission_id) DO NOTHING`)
	if res.Error != nil {
		return fmt.Errorf("failed to grant CRM stage permissions: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		lo.Info("CRM stage permissions backfill: nothing pending")
		return nil
	}
	lo.Info("CRM stage permissions backfill complete", "links_granted", res.RowsAffected)
	return nil
}
