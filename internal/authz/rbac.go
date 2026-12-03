package authz

type Permission string

const (
	PermissionIssuingWrite        Permission = "issuing:write"
	PermissionIssuingRead         Permission = "issuing:read"
	PermissionAcquiringWrite      Permission = "acquiring:write"
	PermissionAcquiringRead       Permission = "acquiring:read"
	PermissionTaxAdmin            Permission = "tax:admin"
	PermissionTaxRead             Permission = "tax:read"
	PermissionPayoutApprove       Permission = "payout:approve"
	PermissionLedgerRead          Permission = "ledger:read"
	PermissionReconciliationWrite Permission = "reconciliation:write"
	PermissionPayoutWrite         Permission = "payout:write"
	PermissionSettlementWrite     Permission = "settlement:write"
	PermissionInvoicingWrite      Permission = "invoicing:write"
	PermissionInvoicingRead       Permission = "invoicing:read"
	PermissionFxWrite             Permission = "fx:write"
	PermissionTreasuryWrite       Permission = "treasury:write"
	PermissionTreasuryRead        Permission = "treasury:read"
	PermissionCardholderWrite     Permission = "cardholder:write"
	PermissionAdmin               Permission = "admin:*"
)

var rolePermissions = map[string][]Permission{
	"operations": {
		PermissionIssuingRead,
		PermissionIssuingWrite,
		PermissionAcquiringRead,
		PermissionAcquiringWrite,
		PermissionCardholderWrite,
		PermissionLedgerRead,
		PermissionReconciliationWrite,
		PermissionInvoicingRead,
		PermissionTreasuryRead,
	},
	"finance": {
		PermissionTaxRead,
		PermissionTaxAdmin,
		PermissionLedgerRead,
		PermissionPayoutApprove,
		PermissionPayoutWrite,
		PermissionSettlementWrite,
		PermissionInvoicingWrite,
		PermissionInvoicingRead,
		PermissionFxWrite,
		PermissionTreasuryWrite,
		PermissionTreasuryRead,
		PermissionAcquiringRead,
	},
	"admin": {PermissionAdmin},
}

func HasPermission(role string, permission Permission) bool {
	for _, granted := range rolePermissions[role] {
		if granted == PermissionAdmin || granted == permission {
			return true
		}
	}
	return false
}

// HasAnyPermission grants when any of the principal's roles carries the
// permission. Principals commonly hold multiple roles.
func HasAnyPermission(roles []string, permission Permission) bool {
	for _, role := range roles {
		if HasPermission(role, permission) {
			return true
		}
	}
	return false
}
