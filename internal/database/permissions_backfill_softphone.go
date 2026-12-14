package database

import (
	"fmt"

	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/zerodha/logf"
	"gorm.io/gorm"
)

// BackfillSoftphonePermissions grants the softphone resources to the system roles
// of existing organizations, with the split SystemRolePermissions gives a fresh
// install: admin, manager and agent use the softphone (sip_calls), only the admin
// manages extensions. Idempotent per organization: one where any live role already
// holds a softphone permission is skipped, so a revocation is not undone on every
// boot. Purely additive; custom roles are never touched.
func BackfillSoftphonePermissions(db *gorm.DB, lo logf.Logger) error {
	resources := []string{models.ResourceSIPCalls, models.ResourceSIPExtensions}
	res := db.Exec(`
		INSERT INTO role_permissions (custom_role_id, permission_id)
		SELECT r.id, target.id
		FROM custom_roles r
		JOIN permissions target ON target.resource IN ?
		WHERE r.deleted_at IS NULL
		  AND r.is_system = true
		  AND (r.name = 'admin' OR (r.name IN ('manager', 'agent') AND target.resource = ?))
		  AND NOT EXISTS (
		    SELECT 1
		    FROM custom_roles r2
		    JOIN role_permissions rp2 ON rp2.custom_role_id = r2.id
		    JOIN permissions p2 ON p2.id = rp2.permission_id
		    WHERE r2.organization_id = r.organization_id
		      AND r2.deleted_at IS NULL
		      AND p2.resource IN ?
		  )
		ON CONFLICT DO NOTHING`, resources, models.ResourceSIPCalls, resources)
	if res.Error != nil {
		return fmt.Errorf("failed to grant the softphone permissions: %w", res.Error)
	}
	lo.Info("softphone permissions backfill complete", "links_granted", res.RowsAffected)
	return nil
}
