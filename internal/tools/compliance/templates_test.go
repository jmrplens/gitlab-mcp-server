// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package compliance

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// templateFields are a template's own fields as GitLab answers them, and
// templateDefinition the file it ships, quoted as the string GitLab answers it
// as.
const (
	templateFields     = `"id":"gid://gitlab/ComplianceManagement::Frameworks::TemplateRegistry::Template/soc2","templateVersion":1,"name":"SOC 2","description":"SOC 2 requirements","color":"#D03E38"`
	templateDefinition = `"{\"version\":1,\"requirements\":[{\"name\":\"Scanning\",\"description\":\"Scan it\",\"controls\":[{\"name\":\"scanner_sast_running\",\"control_type\":\"internal\",\"expression\":{\"field\":\"scanner_sast_running\",\"operator\":\"=\",\"value\":true}}]},{\"name\":\"Review\",\"description\":\"Review it\"}]}"`
)

// oneTemplate is the reply of the read of one template.
func oneTemplate() reply {
	return reply{field: "json", body: `{"data":{"complianceFrameworkTemplates":[{` + templateFields + `,"json":` + templateDefinition + `}]}}`}
}

// wantTemplate is what the template is published as, without its requirements.
func wantTemplate() Template {
	return Template{ID: "soc2", Version: 1, Name: "SOC 2", Description: "SOC 2 requirements", Color: "#D03E38"}
}

// TestListTemplates_AllAreListedWithoutTheirRequirements verifies the list:
// no ID and no definition are asked for, and every template is published.
func TestListTemplates_AllAreListedWithoutTheirRequirements(t *testing.T) {
	client, got := serve(t, reply{field: "complianceFrameworkTemplates", body: `{"data":{"complianceFrameworkTemplates":[{` + templateFields + `}]}}`})
	out, err := ListTemplates(t.Context(), client, ListTemplatesInput{TemplateID: " "})
	if err != nil {
		t.Fatalf("ListTemplates() error = %v", err)
	}
	if want := (ListTemplatesOutput{Templates: []Template{wantTemplate()}}); !reflect.DeepEqual(out, want) {
		t.Errorf("out = %+v, want %+v", out, want)
	}
	if request := (*got)[0]; strings.Contains(request.Query, "json") || len(request.Variables) != 0 {
		t.Errorf("request = %+v, want no definition and no variable", request)
	}
}

// TestListTemplates_One_IsReadWithItsRequirements verifies the read of one
// template, whether the caller gives its name or its global ID.
func TestListTemplates_One_IsReadWithItsRequirements(t *testing.T) {
	want := wantTemplate()
	want.Requirements = []TemplateRequirement{
		{Name: "Scanning", Description: "Scan it", Controls: []TemplateControl{{
			Name: "scanner_sast_running", ControlType: "internal",
			Expression: map[string]any{"field": "scanner_sast_running", "operator": "=", "value": true},
		}}},
		{Name: "Review", Description: "Review it"},
	}
	for _, id := range []string{"soc2", " soc2 ", "gid://gitlab/ComplianceManagement::Frameworks::TemplateRegistry::Template/soc2"} {
		t.Run(id, func(t *testing.T) {
			client, got := serve(t, oneTemplate())
			out, err := ListTemplates(t.Context(), client, ListTemplatesInput{TemplateID: id})
			if err != nil {
				t.Fatalf("ListTemplates() error = %v", err)
			}
			if !reflect.DeepEqual(out.Templates, []Template{want}) {
				t.Errorf("Templates = %+v, want %+v", out.Templates, want)
			}
			if sent := map[string]any{"id": "gid://gitlab/ComplianceManagement::Frameworks::TemplateRegistry::Template/soc2"}; !reflect.DeepEqual((*got)[0].Variables, sent) {
				t.Errorf("variables = %#v, want %#v", (*got)[0].Variables, sent)
			}
		})
	}
}

// TestListTemplates_One_NotReadable_IsAnError verifies a template GitLab does
// not ship and one whose definition cannot be read.
func TestListTemplates_One_NotReadable_IsAnError(t *testing.T) {
	for name, tt := range map[string]struct{ body, want string }{
		"no such template": {`{"data":{"complianceFrameworkTemplates":[]}}`, "404 Not Found"},
		"not JSON":         {`{"data":{"complianceFrameworkTemplates":[{` + templateFields + `,"json":"{"}]}}`, "not the JSON it documents"},
	} {
		t.Run(name, func(t *testing.T) {
			client, _ := serve(t, reply{field: "json", body: tt.body})
			_, err := ListTemplates(t.Context(), client, ListTemplatesInput{TemplateID: "soc2"})
			wantError(t, err, opTemplateList, tt.want)
		})
	}
}

// createdFromTemplate is the reply of the create with the requirements GitLab
// made.
func createdFromTemplate(requirements string) reply {
	return reply{
		field: "createComplianceFrameworkFromTemplate(",
		body:  createdWith(`{"nodes":[` + requirements + `]}`),
	}
}

// createdWith is the answer of the create with the whole connection of the
// requirements as given.
func createdWith(connection string) string {
	return `{"data":{"payload":{"object":{` + frameworkJSON + `,"complianceRequirements":` + connection + `},"errors":[]}}}`
}

// reviewJSON is the template's second requirement as GitLab creates it.
const reviewJSON = `{"id":"gid://gitlab/ComplianceManagement::ComplianceFramework::ComplianceRequirement/12","name":"Review","description":"Review it"}`

// TestCreateFrameworkFromTemplate_SendsWhatReplacesTheTemplate verifies that
// each override is sent only when given.
func TestCreateFrameworkFromTemplate_SendsWhatReplacesTheTemplate(t *testing.T) {
	const gid = "gid://gitlab/ComplianceManagement::Frameworks::TemplateRegistry::Template/soc2"
	tests := []struct {
		name  string
		input CreateFromTemplateInput
		want  map[string]any
	}{
		{"none", CreateFromTemplateInput{}, map[string]any{}},
		{"all", CreateFromTemplateInput{Name: new("n"), Description: new(""), Color: new("#1"), Default: new(true)}, map[string]any{"name": "n", "description": "", "color": "#1", "default": true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.input.NamespacePath, tt.input.TemplateID = "my-group", "soc2"
			tt.want["namespacePath"], tt.want["templateId"] = "my-group", gid
			client, got := serve(t, createdFromTemplate(requirementJSON+","+reviewJSON), oneTemplate())
			out, err := CreateFrameworkFromTemplate(t.Context(), client, tt.input)
			if err != nil {
				t.Fatalf("CreateFrameworkFromTemplate() error = %v", err)
			}
			wantInput(t, (*got)[0], tt.want)
			want := CreateFromTemplateOutput{
				Framework: wantFramework(),
				Requirements: []FrameworkRequirement{wantRequirement(), {
					ID: 12, GID: "gid://gitlab/ComplianceManagement::ComplianceFramework::ComplianceRequirement/12", Name: "Review", Description: "Review it",
				}},
			}
			if !reflect.DeepEqual(out, want) {
				t.Errorf("out = %+v, want %+v", out, want)
			}
		})
	}
}

// TestCreateFrameworkFromTemplate_LeftOut_IsNamed verifies that a requirement
// or a control of the template GitLab did not create is named, since it
// answers no error for one, and that a comparison that could not be made says
// so.
func TestCreateFrameworkFromTemplate_LeftOut_IsNamed(t *testing.T) {
	other := strings.Replace(requirementJSON, "scanner_sast_running", "scanner_dast_running", 1)
	tests := []struct {
		name     string
		created  string
		template reply
		want     []string
	}{
		{"a requirement", requirementJSON, oneTemplate(), []string{`the requirement "Review"`}},
		{"a control", other + "," + reviewJSON, oneTemplate(), []string{`the control "scanner_sast_running" of the requirement "Scanning"`}},
		{"not compared", "", reply{field: "json", body: `{}`, status: http.StatusForbidden}, []string{"reading the template to compare failed"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, _ := serve(t, createdFromTemplate(tt.created), tt.template)
			out, err := CreateFrameworkFromTemplate(t.Context(), client, CreateFromTemplateInput{NamespacePath: "g", TemplateID: "soc2"})
			if err != nil {
				t.Fatalf("CreateFrameworkFromTemplate() error = %v", err)
			}
			wantWarnings(t, out.Warnings, tt.want...)
		})
	}
}

// TestCreateFrameworkFromTemplate_NotShown_IsNotCalledMissing verifies that a
// requirement or a control the answer does not show, because GitLab answered
// the list or an entry of it null, is said to be unknown and never to be one
// GitLab did not create.
func TestCreateFrameworkFromTemplate_NotShown_IsNotCalledMissing(t *testing.T) {
	const scanning, review, control = `whether GitLab created the requirement "Scanning"`, `whether GitLab created the requirement "Review"`, `whether GitLab created the control "scanner_sast_running" of the requirement "Scanning"`
	scanningWith := func(controls string) string {
		return `{"nodes":[{"id":"gid://gitlab/ComplianceManagement::ComplianceFramework::ComplianceRequirement/11","name":"Scanning","complianceRequirementsControls":` + controls + `},` + reviewJSON + `]}`
	}
	tests := []struct {
		name       string
		connection string
		want       []string
	}{
		{"the requirements null", `null`, []string{scanning, review}},
		{"their list null", `{"nodes":null}`, []string{scanning, review}},
		{"one requirement null", `{"nodes":[` + requirementJSON + `,null]}`, []string{review}},
		{"the controls null", scanningWith(`null`), []string{control}},
		{"their list null in a requirement", scanningWith(`{"nodes":null}`), []string{control}},
		{"one control null", scanningWith(`{"nodes":[null]}`), []string{control}},
		{"a null beside all of them", `{"nodes":[` + requirementJSON + `,` + reviewJSON + `,null]}`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, _ := serve(t, reply{field: "createComplianceFrameworkFromTemplate(", body: createdWith(tt.connection)}, oneTemplate())
			out, err := CreateFrameworkFromTemplate(t.Context(), client, CreateFromTemplateInput{NamespacePath: "g", TemplateID: "soc2"})
			if err != nil {
				t.Fatalf("CreateFrameworkFromTemplate() error = %v", err)
			}
			wantWarnings(t, out.Warnings, tt.want...)
			for _, warning := range out.Warnings {
				if strings.Contains(warning, "did not create") || !strings.Contains(warning, "compliance.framework_get") {
					t.Errorf("warning = %q, want it to say the answer is unknown and where to look", warning)
				}
			}
		})
	}
}

// TestCreateFrameworkFromTemplate_BadInput_IsRefusedBeforeAnyRequest verifies
// that the two required fields are refused by name.
func TestCreateFrameworkFromTemplate_BadInput_IsRefusedBeforeAnyRequest(t *testing.T) {
	for name, tt := range map[string]struct {
		input CreateFromTemplateInput
		want  string
	}{
		"no path":     {CreateFromTemplateInput{TemplateID: "soc2"}, "namespace_path"},
		"no template": {CreateFromTemplateInput{NamespacePath: "g", TemplateID: " "}, "template_id"},
	} {
		t.Run(name, func(t *testing.T) {
			client, _ := serve(t)
			_, err := CreateFrameworkFromTemplate(t.Context(), client, tt.input)
			wantError(t, err, tt.want)
		})
	}
}

// TestCreateFrameworkFromTemplate_NotAvailable_NamesTheRelease verifies that a
// GitLab 19.0, which has the mutation in its schema and refuses it while its
// feature flag is off, is answered with the release that has the templates:
// the refusal reads like one about the role or the group.
func TestCreateFrameworkFromTemplate_NotAvailable_NamesTheRelease(t *testing.T) {
	client, _ := serve(t, reply{
		field: "createComplianceFrameworkFromTemplate(",
		body:  `{"data":{"payload":null},"errors":[{"message":"The resource that you are attempting to access does not exist or you don't have permission to perform this action"}]}`,
	})
	_, err := CreateFrameworkFromTemplate(t.Context(), client, CreateFromTemplateInput{NamespacePath: "g", TemplateID: "soc2"})
	wantError(t, err, opCreateFromTemplate, "GitLab has them from release 19.1")
}
