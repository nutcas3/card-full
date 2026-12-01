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
	PermissionAdmin               Permission = "admin:*"
)

var rolePermissions = map[string][]Permission{
	"operations": {
		PermissionIssuingRead,
		PermissionAcquiringRead,
		PermissionLedgerRead,
		PermissionReconciliationWrite,
	},
	"finance": {
		PermissionTaxRead,
		PermissionTaxAdmin,
		PermissionLedgerRead,
		PermissionPayoutApprove,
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
