//go:generate go run ./gen
package config

import (
	"github.com/conductorone/baton-sdk/pkg/field"
)

var (
	AccessTokenField = field.StringField(
		"access-token",
		field.WithDescription("Access Token used to authenticate with the Atlassian API."),
		field.WithRequired(true),
		field.WithIsSecret(true),
		field.WithDisplayName("Access Token"),
	)

	OrganizationIDField = field.StringField(
		"organization-id",
		field.WithDescription("Organization that will be synchronized."),
		field.WithRequired(true),
		field.WithDisplayName("Organization ID"),
	)

	ScimTokenField = field.StringField(
		"scim-token",
		field.WithDescription("SCIM Token used for user provisioning operations."),
		field.WithRequired(false),
		field.WithIsSecret(true),
		field.WithDisplayName("SCIM Token"),
	)

	ScimBaseUrlField = field.StringField(
		"scim-base-url",
		field.WithDescription("The SCIM base URL for user provisioning (you can get it along with the token)"),
		field.WithRequired(false),
		field.WithDisplayName("SCIM Base URL"),
	)

	BaseURLField = field.StringField(
		"base-url",
		field.WithDisplayName("Base URL"),
		field.WithDescription("Override the Atlassian Admin API URL (for testing)"),
		field.WithHidden(true),
		field.WithExportTarget(field.ExportTargetCLIOnly),
	)

	ValidateWorkspaceRolesField = field.BoolField(
		"validate-workspace-roles",
		field.WithDescription("When enabled (default), workspace role entitlements are limited to the roles "+
			"registered for each workspace's product type; an unknown or missing product type falls back to "+
			"the full historical role list with a one-shot warning. When disabled, the connector emits the "+
			"full historical role list for every workspace."),
		field.WithDefaultValue(true),
		field.WithDisplayName("Validate Workspace Roles"),
	)

	ConfigurationFields = []field.SchemaField{
		AccessTokenField,
		OrganizationIDField,
		ScimTokenField,
		ScimBaseUrlField,
		BaseURLField,
		ValidateWorkspaceRolesField,
	}
)

var Configuration = field.NewConfiguration(
	ConfigurationFields,
	field.WithConnectorDisplayName("Atlassian"),
	field.WithHelpUrl("/docs/baton/atlassian"),
	field.WithIconUrl("/static/app-icons/atlassian.svg"),
)
