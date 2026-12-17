// Package gorm holds the GORM models that correspond one-to-one with the PostgreSQL tables.
//
// Earlier models that diverged from docs/design/table-definitions.md were removed;
// models are added to this package as needed, following the DDL in docs/design/table-definitions.md
// (field names/types/constraints strictly aligned with the DDL, trait_level is a nullable *int, channels does not contain the deprecated columns
// member_count/member_limit/admin_limit/visibility, etc.).
package gorm
