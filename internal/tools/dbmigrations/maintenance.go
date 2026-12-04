// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dbmigrations

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the pending migrations and the database dictionary, with the
// escaped database name, and the table name where one is named, in their
// segments. client-go models none of them, so each request is built here.
const (
	pendingMigrationsPath = "admin/migrations/pending"
	dictionaryTablesPath  = "databases/%s/dictionary/tables"
	dictionaryTablePath   = "admin/databases/%s/dictionary/tables/%s"
)

// The operations the pending migration and dictionary actions wrap their
// errors with.
const (
	opPendingMigrations   = "gitlab_admin_db_migration_pending_list"
	opDictionaryTableList = "gitlab_admin_db_dictionary_table_list"
	opDictionaryTableGet  = "gitlab_admin_db_dictionary_table_get"
)

// The parameters that name a database and one of its tables.
const (
	paramDatabaseName = "database_name"
	paramTableName    = "table_name"
)

// The hints a refused database maintenance request carries. GitLab checks a
// database name against the databases it runs (Grape's values:) before the
// route does anything, so an unknown one is a 400, never a 404.
const (
	hintDatabaseAdmin      = "the database maintenance routes require administrator access"
	hintDatabaseUnknown    = "GitLab knows no such database; the database is main, or ci on an instance with a separate CI database"
	hintDictionaryRefused  = hintDatabaseUnknown + ", and table_size is small, medium, large or over_limit"
	hintDictionaryNotFound = "GitLab's dictionary has no such table in that database; list them with admin.db_dictionary_table_list"
)

// adminRefusals is what a refusal of an administrator route that takes a
// database name means, before any meaning of the route's own.
var adminRefusals = refusals{permission: hintDatabaseAdmin, badRequest: hintDatabaseUnknown}

// PendingInput names the database whose pending migrations are listed.
type PendingInput struct {
	Database string `json:"database,omitempty" url:"database,omitempty" jsonschema:"Database to read the migrations of, such as main or ci. Defaults to main"`
}

// PendingMigration is one migration not yet run, as Database::
// ListMigrationsService describes it.
type PendingMigration struct {
	Version  int64  `json:"version"`
	Name     string `json:"name"`
	Filename string `json:"filename"`
	Status   string `json:"status"`
}

// PendingOutput is every migration of a database GitLab has not run yet,
// answered whole rather than by page.
type PendingOutput struct {
	toolutil.HintableOutput
	PendingMigrations []PendingMigration `json:"pending_migrations"`
	Database          string             `json:"database"`
	TotalPending      int                `json:"total_pending"`
}

// ListPending lists the migrations of a database GitLab has not run yet,
// through GET /admin/migrations/pending.
func ListPending(ctx context.Context, client *gitlabclient.Client, input PendingInput) (PendingOutput, error) {
	if err := ctx.Err(); err != nil {
		return PendingOutput{}, err
	}
	var out PendingOutput
	if err := send(ctx, client, opPendingMigrations, http.MethodGet, pendingMigrationsPath, input, adminRefusals, &out); err != nil {
		return PendingOutput{}, err
	}
	if out.PendingMigrations == nil {
		out.PendingMigrations = []PendingMigration{}
	}
	return out, nil
}

// DictionaryListInput names the database whose dictionary tables are listed.
type DictionaryListInput struct {
	DatabaseName string `json:"database_name"        url:"-"                    jsonschema:"Database whose tables are listed, such as main or ci,required"`
	TableSize    string `json:"table_size,omitempty" url:"table_size,omitempty" jsonschema:"Return only tables of this size classification: small, medium, large or over_limit"`
}

// DictionaryGetInput names one table of a database's dictionary.
type DictionaryGetInput struct {
	DatabaseName string `json:"database_name" jsonschema:"Database the table belongs to: main or ci,required"`
	TableName    string `json:"table_name"    jsonschema:"Name of the table, such as projects,required"`
}

// DictionaryTable is one table of GitLab's database dictionary, as API::
// Entities::Dictionary::Table renders it.
type DictionaryTable struct {
	toolutil.HintableOutput
	TableName         string   `json:"table_name"`
	FeatureCategories []string `json:"feature_categories"`
	TableSize         string   `json:"table_size,omitempty"`
}

// DictionaryListOutput is every table of a database's dictionary, which
// GitLab reads from the dictionary files in its code and answers whole.
type DictionaryListOutput struct {
	toolutil.HintableOutput
	Tables []DictionaryTable `json:"tables"`
}

// ListDictionaryTables lists the tables of a database's dictionary, through
// GET /databases/:database_name/dictionary/tables, which any authenticated
// user may read.
func ListDictionaryTables(ctx context.Context, client *gitlabclient.Client, input DictionaryListInput) (DictionaryListOutput, error) {
	if err := requireName(ctx, opDictionaryTableList, paramDatabaseName, input.DatabaseName); err != nil {
		return DictionaryListOutput{}, err
	}
	path := fmt.Sprintf(dictionaryTablesPath, url.PathEscape(input.DatabaseName))
	var tables []DictionaryTable
	if err := send(ctx, client, opDictionaryTableList, http.MethodGet, path, input, refusals{badRequest: hintDictionaryRefused}, &tables); err != nil {
		return DictionaryListOutput{}, err
	}
	if tables == nil {
		tables = []DictionaryTable{}
	}
	return DictionaryListOutput{Tables: tables}, nil
}

// GetDictionaryTable reads one table of a database's dictionary, through GET
// /admin/databases/:database_name/dictionary/tables/:table_name.
func GetDictionaryTable(ctx context.Context, client *gitlabclient.Client, input DictionaryGetInput) (DictionaryTable, error) {
	if err := requireName(ctx, opDictionaryTableGet, paramDatabaseName, input.DatabaseName); err != nil {
		return DictionaryTable{}, err
	}
	if strings.TrimSpace(input.TableName) == "" {
		return DictionaryTable{}, toolutil.ErrRequiredString(opDictionaryTableGet, paramTableName)
	}
	path := fmt.Sprintf(dictionaryTablePath, url.PathEscape(input.DatabaseName), url.PathEscape(input.TableName))
	var table DictionaryTable
	why := adminRefusals
	why.notFound = hintDictionaryNotFound
	if err := send(ctx, client, opDictionaryTableGet, http.MethodGet, path, nil, why, &table); err != nil {
		return DictionaryTable{}, err
	}
	if table.FeatureCategories == nil {
		table.FeatureCategories = []string{}
	}
	return table, nil
}

// requireName refuses, before any request, a call that has ended or leaves
// the named string parameter empty.
func requireName(ctx context.Context, op, field, value string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(value) == "" {
		return toolutil.ErrRequiredString(op, field)
	}
	return nil
}

// refusals is what a database maintenance request's refusals mean: a refusal
// of the caller's permission, a 400, a 404 and, for a request GitLab refuses
// in some states, a 422. An empty hint leaves that refusal with GitLab's
// message alone.
type refusals struct {
	permission, badRequest, notFound, unprocessable string
}

// send sends one database maintenance request, the query of a GET or the body
// of a PUT in opt, and decodes the answer into out when out is not nil. A
// refusal carries the hint why names for it. The method and the path are
// arguments of their own, so what each action sends can be read from the
// literals its handler passes.
func send(ctx context.Context, client *gitlabclient.Client, op, method, path string, opt any, why refusals, out any) error {
	req, err := client.GL().NewRequest(method, path, opt, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErr(op, err)
	}
	if _, err = client.GL().Do(req, out); err != nil {
		return refusal(op, err, why)
	}
	return nil
}

// refusal wraps err with the hint why names for its status, or with GitLab's
// message alone.
func refusal(op string, err error, why refusals) error {
	hint := ""
	switch {
	case toolutil.IsPermissionRefusal(err):
		hint = why.permission
	case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
		hint = why.badRequest
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		hint = why.notFound
	case toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity):
		hint = why.unprocessable
	}
	if hint == "" {
		return toolutil.WrapErrWithMessage(op, err)
	}
	return toolutil.WrapErrWithHint(op, err, hint)
}
