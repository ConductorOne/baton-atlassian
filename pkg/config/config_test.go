package config

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/conductorone/baton-sdk/pkg/field"
)

// TestValidateWorkspaceRolesField pins the field definition the docs and the emitted
// entitlement behavior depend on: it exists in ConfigurationFields, defaults to true,
// and its exported schema entry carries the display name and bool default the
// capabilities_and_config CI check regenerates config_schema.json from.
func TestValidateWorkspaceRolesField(t *testing.T) {
	idx := slices.IndexFunc(ConfigurationFields, func(f field.SchemaField) bool {
		return f.GetName() == "validate-workspace-roles"
	})
	if idx < 0 {
		t.Fatal("ConfigurationFields is missing the validate-workspace-roles field")
	}
	f := ConfigurationFields[idx]

	def, err := field.GetDefaultValue[bool](f)
	if err != nil {
		t.Fatalf("GetDefaultValue: %v", err)
	}
	if def == nil || *def != true {
		t.Errorf("validate-workspace-roles default = %v, want true (validation must be default-ON)", def)
	}
	if f.GetDescription() == "" {
		t.Error("validate-workspace-roles has an empty description")
	}
}

func TestValidateWorkspaceRolesSchemaExport(t *testing.T) {
	// Marshal via the Configuration.MarshalJSON hook (pointer receiver) so this goes
	// through the same protojson path `./connector config` uses to emit config_schema.json.
	raw, err := json.Marshal(&Configuration)
	if err != nil {
		t.Fatalf("marshal Configuration: %v", err)
	}

	var doc struct {
		Fields []struct {
			Name        string `json:"name"`
			DisplayName string `json:"displayName"`
			BoolField   *struct {
				DefaultValue bool `json:"defaultValue"`
			} `json:"boolField"`
		} `json:"fields"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal schema: %v", err)
	}

	idx := slices.IndexFunc(doc.Fields, func(f struct {
		Name        string `json:"name"`
		DisplayName string `json:"displayName"`
		BoolField   *struct {
			DefaultValue bool `json:"defaultValue"`
		} `json:"boolField"`
	}) bool {
		return f.Name == "validate-workspace-roles"
	})
	if idx < 0 {
		t.Fatalf("exported schema is missing validate-workspace-roles: %s", raw)
	}
	f := doc.Fields[idx]
	if f.DisplayName != "Validate Workspace Roles" {
		t.Errorf("displayName = %q, want %q (BUGBOT requires WithDisplayName)", f.DisplayName, "Validate Workspace Roles")
	}
	if f.BoolField == nil || !f.BoolField.DefaultValue {
		t.Errorf("boolField default = %+v, want true", f.BoolField)
	}
}
