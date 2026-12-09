package models

import (
	"strings"
	"testing"
)

// CRM etapa 2: managing stages and working deals are independent permissions, distributed per profile
// (spec 2026-12-07-crm-pipeline-etapas §4.0).
func TestCRMPermissions_ProfileMatrix(t *testing.T) {
	sys := SystemRolePermissions()
	profiles := map[string][]string{}
	for _, p := range TeamProfiles() {
		profiles[p.Key] = p.Permissions
	}
	has := func(keys []string, k string) bool {
		for _, x := range keys {
			if x == k {
				return true
			}
		}
		return false
	}

	type want struct{ read, write, del, pipelines, moveDeals bool }
	cases := map[string]struct {
		keys []string
		want want
	}{
		"admin":              {sys["admin"], want{true, true, true, true, true}},
		"manager":            {sys["manager"], want{true, true, true, false, true}},
		"agent":              {sys["agent"], want{true, false, false, false, true}},
		"gerente_comercial":  {profiles["gerente_comercial"], want{true, true, true, false, true}},
		"vendas (vendedor)":  {profiles["vendas"], want{true, false, false, false, true}},
		"consulta_comercial": {profiles["consulta_comercial"], want{true, false, false, false, false}},
	}
	for name, c := range cases {
		if c.keys == nil {
			t.Fatalf("%s: profile not found", name)
		}
		got := want{
			has(c.keys, "crm.stages:read"), has(c.keys, "crm.stages:write"), has(c.keys, "crm.stages:delete"),
			has(c.keys, "crm.pipelines:write"), has(c.keys, "sales_opportunities:write"),
		}
		if got != c.want {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
		if has(c.keys, "crm.stages:read") && !has(c.keys, "sales_opportunities:read") {
			t.Errorf("%s: crm.stages without sales_opportunities:read", name)
		}
	}

	// Profiles that are not commercial never see the CRM configuration, and the commercial ones never
	// receive Protocolos permissions just because the old catalog group was called "CRM".
	for _, key := range []string{"sac", "logistica", "juridico"} {
		for _, k := range profiles[key] {
			if strings.HasPrefix(k, "crm.") {
				t.Errorf("%s must not carry %s", key, k)
			}
		}
	}
	for _, key := range []string{"gerente_comercial", "consulta_comercial"} {
		for _, k := range profiles[key] {
			if strings.HasPrefix(k, "occurrences") {
				t.Errorf("%s must not carry Protocolos permission %s", key, k)
			}
		}
	}
}

// The new resources live in the commercial group, not in the Protocolos one (key "crm").
func TestCRMPermissions_InSalesGroup(t *testing.T) {
	for _, r := range []string{ResourceCRMStages, ResourceCRMPipelines} {
		for _, a := range []string{ActionRead, ActionWrite, ActionDelete} {
			if g, _, _ := PermissionPresentation(r, a); g != "sales" {
				t.Errorf("%s:%s in group %q, want sales", r, a, g)
			}
		}
	}
}
