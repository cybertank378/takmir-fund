package entity_test

import (
	"testing"

	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain/entity"
)

func TestPlanPolicyMatrix(t *testing.T) {
	if entity.PlanFree.Rank() != 1 || entity.PlanPro.Rank() != 2 || entity.PlanEnterprise.Rank() != 3 {
		t.Fatalf("unexpected plan ranks: FREE=%d PRO=%d ENTERPRISE=%d",
			entity.PlanFree.Rank(), entity.PlanPro.Rank(), entity.PlanEnterprise.Rank())
	}

	if got := entity.MaxActiveMembers(entity.PlanFree); got != 3 {
		t.Fatalf("MaxActiveMembers(FREE) = %d, want 3", got)
	}
	if got := entity.MaxActiveMembers(entity.PlanPro); got != 15 {
		t.Fatalf("MaxActiveMembers(PRO) = %d, want 15", got)
	}
	if got := entity.MaxActiveMembers(entity.PlanEnterprise); got != 0 {
		t.Fatalf("MaxActiveMembers(ENTERPRISE) = %d, want 0 (unlimited)", got)
	}

	cases := []struct {
		name    string
		plan    entity.PlanCode
		status  string
		feature string
		want    bool
	}{
		{"FREE cannot use custom_domain", entity.PlanFree, "ACTIVE", "custom_domain", false},
		{"FREE cannot use bank_reconciliation", entity.PlanFree, "ACTIVE", "bank_reconciliation", false},
		{"FREE cannot use recurring_pledges", entity.PlanFree, "ACTIVE", "recurring_pledges", false},
		{"PRO ACTIVE can use custom_domain", entity.PlanPro, "ACTIVE", "custom_domain", true},
		{"PRO TRIAL can use bank_reconciliation", entity.PlanPro, "TRIAL", "bank_reconciliation", true},
		{"PRO PAST_DUE cannot use bank_reconciliation", entity.PlanPro, "PAST_DUE", "bank_reconciliation", false},
		{"PRO CANCELED cannot use recurring_pledges", entity.PlanPro, "CANCELED", "recurring_pledges", false},
		{"PRO cannot use unlimited_users", entity.PlanPro, "ACTIVE", "unlimited_users", false},
		{"PRO cannot use annual_donor_summary", entity.PlanPro, "ACTIVE", "annual_donor_summary", false},
		{"ENTERPRISE ACTIVE can use all features", entity.PlanEnterprise, "ACTIVE", "annual_donor_summary", true},
		{"ENTERPRISE ACTIVE can use unlimited_users", entity.PlanEnterprise, "ACTIVE", "unlimited_users", true},
		{"ENTERPRISE ACTIVE can use custom_domain", entity.PlanEnterprise, "ACTIVE", "custom_domain", true},
		{"ENTERPRISE CANCELED blocked", entity.PlanEnterprise, "CANCELED", "annual_donor_summary", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := entity.CanUseFeature(tc.plan, tc.status, tc.feature); got != tc.want {
				t.Fatalf("CanUseFeature(%s, %s, %s) = %v, want %v", tc.plan, tc.status, tc.feature, got, tc.want)
			}
		})
	}
}
