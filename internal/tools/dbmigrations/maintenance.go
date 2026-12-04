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

// The hints a refused database maintenance request carries.
const (
	hintDatabaseAdmin      = "the database maintenance routes require administrator access"
	hintDatabaseNotFound   = "GitLab knows no such database; the database is main, or ci on an instance with a separate CI database"
	hintDictionaryNotFound = "GitLab's dictionary has no such table in that database; list them with admin.db_dictionary_table_list"
)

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
	err := send(ctx, client, call{op: opPendingMigrations, method: http.MethodGet, path: pendingMigrationsPath, opt: input, notFound: hintDatabaseNotFound}, &out)
	if err != nil {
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
	if err := send(ctx, client, call{op: opDictionaryTableList, method: http.MethodGet, path: path, opt: input, notFound: hintDatabaseNotFound}, &tables); err != nil {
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
	if err := send(ctx, client, call{op: opDictionaryTableGet, method: http.MethodGet, path: path, notFound: hintDictionaryNotFound}, &table); err != nil {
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

// call is one database maintenance request: the operation its errors are
// wrapped with, the route, the query of a GET or the body of a PUT, what a
// 404 means for it and, for a request GitLab refuses in some states, what its
// 422 means.
type call struct {
	op, method, path, notFound, unprocessable string
	opt                                       any
}

// send sends c and decodes the answer into out when out is not nil. A
// refusal carries the hint its status names.
func send(ctx context.Context, client *gitlabclient.Client, c call, out any) error {
	req, err := client.GL().NewRequest(c.method, c.path, c.opt, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErr(c.op, err)
	}
	if _, err = client.GL().Do(req, out); err != nil {
		switch {
		case toolutil.IsHTTPStatus(err, http.StatusForbidden):
			return toolutil.WrapErrWithHint(c.op, err, hintDatabaseAdmin)
		case toolutil.IsHTTPStatus(err, http.StatusNotFound):
			return toolutil.WrapErrWithHint(c.op, err, c.notFound)
		case c.unprocessable != "" && toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity):
			return toolutil.WrapErrWithHint(c.op, err, c.unprocessable)
		default:
			return toolutil.WrapErrWithMessage(c.op, err)
		}
	}
	return nil
}
