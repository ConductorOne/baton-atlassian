package config

import (
	"testing"

	"github.com/conductorone/baton-sdk/pkg/field"
)

// C1 stores false for a checkbox missing from an API or Terraform config, so false has to be
// the default for a missing value to mean the same thing everywhere.
func TestOfferAllWorkspaceRolesDefaultsToFalse(t *testing.T) {
	value, err := field.GetDefaultValue[bool](OfferAllWorkspaceRolesField)
	if err != nil {
		t.Fatal(err)
	}
	if value == nil || *value {
		t.Errorf("default = %v, want false", value)
	}
}
