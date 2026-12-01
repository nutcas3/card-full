package authz

import "testing"

func TestHasPermission(t *testing.T) {
	if !HasPermission("finance", PermissionTaxAdmin) {
		t.Fatal("expected finance role to administer tax")
	}
	if HasPermission("operations", PermissionTaxAdmin) {
		t.Fatal("did not expect operations role to administer tax")
	}
	if !HasPermission("admin", PermissionPayoutApprove) {
		t.Fatal("expected admin role to have all permissions")
	}
}
