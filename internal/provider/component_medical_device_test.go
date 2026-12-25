package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/defaults"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	rearm "github.com/relizaio/rearm-client-go"
)

// FDAW-506 (FDAW-158 part 4, ARCH r9 3.6 with table 3.6a, tests 4.5): rearm_component.medical_device.

// fakeCatalogServer answers ExportCatalog with the component it holds and ApplyCatalog with the result the
// case sets, recording each applied spec. afterApply, when set, is what the export holds after an apply.
type fakeCatalogServer struct {
	component  map[string]any
	afterApply map[string]any
	applyError string
	applied    []map[string]any
}

func (f *fakeCatalogServer) start(t *testing.T) *componentResource {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			OperationName string         `json:"operationName"`
			Variables     map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		var data any
		switch req.OperationName {
		case "ExportCatalog":
			components := []any{}
			if f.component != nil {
				components = append(components, f.component)
			}
			data = map[string]any{"exportCatalogProgrammatic": map[string]any{
				"kind": "CATALOG", "version": 1, "authoritative": false, "components": components}}
		case "ApplyCatalog":
			spec, _ := req.Variables["spec"].(map[string]any)
			f.applied = append(f.applied, spec)
			name := ""
			if cs, _ := spec["components"].([]any); len(cs) == 1 {
				name, _ = cs[0].(map[string]any)["name"].(string)
			}
			change := map[string]any{"kind": "CATALOG", "name": name, "action": "UPDATE", "fields": []any{},
				"message": nil, "warnings": []any{}}
			errors := 0
			if f.applyError != "" {
				change["action"], change["message"], errors = "ERROR", f.applyError, 1
			} else if f.afterApply != nil {
				f.component = f.afterApply
			}
			data = map[string]any{"applyCatalogProgrammatic": map[string]any{
				"kind": "CATALOG", "dryRun": false, "specHash": "h", "created": 0, "updated": 1 - errors,
				"unchanged": 0, "archived": 0, "errors": errors, "changes": []any{change}}}
		default:
			http.Error(w, "unexpected operation "+req.OperationName, http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(srv.Close)
	c, err := rearm.New(srv.URL, "id", "secret", rearm.WithoutTokenExchange())
	if err != nil {
		t.Fatal(err)
	}
	return &componentResource{client: c}
}

func sv(s string) types.String { return types.StringValue(s) }

// emptyMD is the block with nothing configured: every value null, udi_bearing at its default false.
func emptyMD() *medicalDeviceModel {
	return &medicalDeviceModel{IssuingAgency: types.StringNull(), UdiBearing: types.BoolValue(false),
		BrandName: types.StringNull(), CompanyName: types.StringNull(), GmdnCode: types.StringNull(),
		EndOfSupport: types.StringNull(), EndOfLife: types.StringNull(),
		FdaPremarket: types.StringNull(), SbomRecipe: types.StringNull()}
}

// profileMD is a block with every profile attribute configured.
func profileMD() *medicalDeviceModel {
	m := emptyMD()
	m.IssuingAgency, m.UdiBearing = sv("GS1"), types.BoolValue(true)
	m.BrandName, m.CompanyName, m.GmdnCode = sv("Acme Pump"), sv("Acme Corp"), sv("12345")
	return m
}

func with(m *medicalDeviceModel, f func(*medicalDeviceModel)) *medicalDeviceModel {
	c := *m
	f(&c)
	return &c
}

func ptr[T any](v T) *T { return &v }

// profileExport is the export's block for profileMD.
func profileExport() *rearm.CatalogMedicalDeviceInput {
	return &rearm.CatalogMedicalDeviceInput{IssuingAgency: ptr(rearm.IssuingAgencyGs1), UdiBearing: ptr(true),
		GudidDefaults: &rearm.GudidDefaultsInput{BrandName: ptr("Acme Pump"), CompanyName: ptr("Acme Corp"), GmdnCode: ptr("12345")}}
}

func withExport(e *rearm.CatalogMedicalDeviceInput, f func(*rearm.CatalogMedicalDeviceInput)) *rearm.CatalogMedicalDeviceInput {
	c := *e
	f(&c)
	return &c
}

// assertSameBlock compares every attribute of the block: non-null where want is, each value equal.
func assertSameBlock(t *testing.T, got, want *medicalDeviceModel) {
	t.Helper()
	if (got == nil) != (want == nil) {
		t.Fatalf("block null = %v, want %v", got == nil, want == nil)
	}
	if got == nil {
		return
	}
	pairs := map[string][2]any{
		"issuing_agency": {got.IssuingAgency, want.IssuingAgency}, "udi_bearing": {got.UdiBearing, want.UdiBearing},
		"brand_name": {got.BrandName, want.BrandName}, "company_name": {got.CompanyName, want.CompanyName},
		"gmdn_code": {got.GmdnCode, want.GmdnCode}, "end_of_support": {got.EndOfSupport, want.EndOfSupport},
		"end_of_life": {got.EndOfLife, want.EndOfLife}, "fda_premarket": {got.FdaPremarket, want.FdaPremarket},
		"sbom_recipe": {got.SbomRecipe, want.SbomRecipe},
	}
	for name, p := range pairs {
		switch g := p[0].(type) {
		case types.String:
			if !g.Equal(p[1].(types.String)) {
				t.Errorf("%s = %v, want %v", name, g, p[1])
			}
		case types.Bool:
			if !g.Equal(p[1].(types.Bool)) {
				t.Errorf("%s = %v, want %v", name, g, p[1])
			}
		}
	}
}

// exportComponent is the export's entry for a product p1 with the given block (nil: no block).
func exportComponent(typ string, md map[string]any) map[string]any {
	c := map[string]any{"name": "p1", "type": typ, "deviceClass": "MEDICAL_TRACKED"}
	if md != nil {
		c["medicalDevice"] = md
	}
	return c
}

func componentSchema(t *testing.T) schema.Schema {
	t.Helper()
	resp := &resource.SchemaResponse{}
	(&componentResource{}).Schema(context.Background(), resource.SchemaRequest{}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	return resp.Schema
}

func rawOf(t *testing.T, s schema.Schema, m *componentModel) tftypes.Value {
	t.Helper()
	st := tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(context.Background()), nil)}
	if d := st.Set(context.Background(), m); d.HasError() {
		t.Fatal(d)
	}
	return st.Raw
}

func nullRaw(s schema.Schema) tftypes.Value {
	return tftypes.NewValue(s.Type().TerraformType(context.Background()), nil)
}

func product(md *medicalDeviceModel) componentModel {
	return componentModel{Name: sv("p1"), Type: sv("PRODUCT"), DeviceClass: sv("MEDICAL_TRACKED"), MedicalDevice: md}
}

func TestMedicalDeviceToSpec(t *testing.T) {
	m := product(nil)
	if got := m.toSpec().Components[0].MedicalDevice; got != nil {
		t.Errorf("an absent block sends no medicalDevice: %+v", got)
	}

	full := with(profileMD(), func(md *medicalDeviceModel) {
		md.IssuingAgency = sv("HIBCC")
		md.EndOfSupport, md.EndOfLife = sv("2030-01-31"), sv("2032-12-31")
		md.FdaPremarket, md.SbomRecipe = sv("ENABLED"), sv("fda")
	})
	m = product(full)
	in := m.toSpec().Components[0].MedicalDevice
	if in == nil || in.IssuingAgency == nil || *in.IssuingAgency != rearm.IssuingAgencyHibcc || in.UdiBearing == nil || !*in.UdiBearing {
		t.Fatalf("the profile is sent: %+v", in)
	}
	if g := in.GudidDefaults; g == nil || *g.BrandName != "Acme Pump" || *g.CompanyName != "Acme Corp" || *g.GmdnCode != "12345" {
		t.Errorf("the GUDID strings are sent: %+v", g)
	}
	if w := in.DeviceSupportWindow; w == nil || *w.Eos != "2030-01-31" || *w.Eol != "2032-12-31" {
		t.Errorf("the window is sent: %+v", w)
	}
	if in.FdaPremarket == nil || *in.FdaPremarket != rearm.PackageKindStateEnabled || in.SbomRecipe == nil || *in.SbomRecipe != "fda" {
		t.Errorf("the FDA part is sent: %v %v", in.FdaPremarket, in.SbomRecipe)
	}
	if in.ClearDeviceSupportWindow != nil {
		t.Error("a clear is never sent")
	}

	// Nothing configured but the block: udi_bearing false, everything else not sent.
	m = product(emptyMD())
	in = m.toSpec().Components[0].MedicalDevice
	if in == nil || in.UdiBearing == nil || *in.UdiBearing || in.IssuingAgency != nil {
		t.Fatalf("an empty block sends udiBearing false and no agency: %+v", in)
	}
	if in.GudidDefaults != nil || in.DeviceSupportWindow != nil || in.FdaPremarket != nil || in.SbomRecipe != nil || in.ClearDeviceSupportWindow != nil {
		t.Errorf("unset strings, dates and FDA part are not sent: %+v", in)
	}
	js, _ := json.Marshal(in)
	for _, k := range []string{"gudidDefaults", "deviceSupportWindow"} {
		if strings.Contains(string(js), k) {
			t.Errorf("%s is left out of the request: %s", k, js)
		}
	}
	// udi_bearing unknown or null (not through the schema default) is sent false too.
	m = product(with(emptyMD(), func(md *medicalDeviceModel) { md.UdiBearing = types.BoolNull() }))
	if in = m.toSpec().Components[0].MedicalDevice; in.UdiBearing == nil || *in.UdiBearing {
		t.Errorf("a null udi_bearing is sent false: %v", in.UdiBearing)
	}

	// One string set: the others are sent null; one date set: the other is not sent.
	m = product(with(emptyMD(), func(md *medicalDeviceModel) { md.CompanyName, md.EndOfLife = sv("Acme Corp"), sv("2031-05-01") }))
	in = m.toSpec().Components[0].MedicalDevice
	if g := in.GudidDefaults; g == nil || g.BrandName != nil || g.GmdnCode != nil || *g.CompanyName != "Acme Corp" {
		t.Errorf("unset profile strings are null: %+v", g)
	}
	if w := in.DeviceSupportWindow; w == nil || w.Eos != nil || *w.Eol != "2031-05-01" {
		t.Errorf("an unset window date is nil: %+v", w)
	}
	js, _ = json.Marshal(in.GudidDefaults)
	if !strings.Contains(string(js), `"brandName":null`) {
		t.Errorf("an unset string is sent as null: %s", js)
	}
}

func TestMedicalDeviceValidators(t *testing.T) {
	ctx := context.Background()
	run := func(v validator.String, attr, value string) []string {
		resp := &validator.StringResponse{}
		v.ValidateString(ctx, validator.StringRequest{Path: path.Root("medical_device").AtName(attr), ConfigValue: sv(value)}, resp)
		var out []string
		for _, d := range resp.Diagnostics.Errors() {
			out = append(out, d.Detail())
		}
		return out
	}
	s := componentSchema(t)
	block := s.Attributes["medical_device"].(schema.SingleNestedAttribute)
	if !block.IsOptional() || block.IsComputed() {
		t.Error("medical_device is Optional, not Computed")
	}
	validatorOf := func(attr string) validator.String {
		vs := block.Attributes[attr].(schema.StringAttribute).Validators
		if len(vs) != 1 {
			t.Fatalf("%s has one validator, has %d", attr, len(vs))
		}
		return vs[0]
	}
	agency, state, eos, eol := validatorOf("issuing_agency"), validatorOf("fda_premarket"), validatorOf("end_of_support"), validatorOf("end_of_life")

	if got := run(agency, "issuing_agency", "GS2"); len(got) != 1 || got[0] != "medical_device.issuing_agency must be one of GS1, HIBCC, ICCBBA" {
		t.Errorf("an invalid agency is refused: %v", got)
	}
	for _, ok := range []string{"GS1", "HIBCC", "ICCBBA"} {
		if got := run(agency, "issuing_agency", ok); len(got) != 0 {
			t.Errorf("%s is accepted: %v", ok, got)
		}
	}
	if got := run(state, "fda_premarket", "ON"); len(got) != 1 || got[0] != "medical_device.fda_premarket must be one of ENABLED, DISABLED" {
		t.Errorf("an invalid state is refused: %v", got)
	}
	if got := run(state, "fda_premarket", "enabled"); len(got) != 1 {
		t.Errorf("the state is case-sensitive: %v", got)
	}
	for _, ok := range []string{"ENABLED", "DISABLED"} {
		if got := run(state, "fda_premarket", ok); len(got) != 0 {
			t.Errorf("%s is accepted: %v", ok, got)
		}
	}
	for _, v := range []validator.String{eos, eol} {
		for _, bad := range []string{"2026-1-01", "26-01-01", "2026/01/01", "2026-01-01T00:00:00Z", " 2026-01-01", ""} {
			if got := run(v, "end_of_support", bad); len(got) != 1 {
				t.Errorf("a bad date %q is refused: %v", bad, got)
			}
		}
		if got := run(v, "end_of_support", "2027-12-31"); len(got) != 0 {
			t.Errorf("a date is accepted: %v", got)
		}
	}
	for _, attr := range []string{"brand_name", "company_name", "gmdn_code"} {
		if _, ok := validatorOf(attr).(gudidTextValidator); !ok {
			t.Errorf("%s takes gudidTextValidator", attr)
		}
	}
	if len(block.Attributes["sbom_recipe"].(schema.StringAttribute).Validators) != 0 {
		t.Error("sbom_recipe has no attribute validator; its requires check is in ValidateConfig")
	}
	udi := block.Attributes["udi_bearing"].(schema.BoolAttribute)
	if !udi.IsOptional() || !udi.IsComputed() || udi.Default == nil {
		t.Error("udi_bearing is Optional + Computed with a default")
	}
	dresp := &defaults.BoolResponse{}
	udi.Default.DefaultBool(ctx, defaults.BoolRequest{}, dresp)
	if !dresp.PlanValue.Equal(types.BoolValue(false)) {
		t.Errorf("udi_bearing defaults to false: %v", dresp.PlanValue)
	}
}

func validateConfig(t *testing.T, m componentModel) []string {
	t.Helper()
	s := componentSchema(t)
	resp := &resource.ValidateConfigResponse{}
	(&componentResource{}).ValidateConfig(context.Background(),
		resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: s, Raw: rawOf(t, s, &m)}}, resp)
	var out []string
	for _, d := range resp.Diagnostics.Errors() {
		out = append(out, d.Detail())
	}
	return out
}

func TestMedicalDeviceValidateConfig(t *testing.T) {
	component := func(md *medicalDeviceModel) componentModel {
		m := product(md)
		m.Type = sv("COMPONENT")
		return m
	}
	// 3.6a row 14: fda_premarket or sbom_recipe on a COMPONENT is refused at plan.
	if got := validateConfig(t, component(with(profileMD(), func(md *medicalDeviceModel) { md.FdaPremarket = sv("ENABLED") }))); len(got) != 1 || got[0] != fdaPremarketOnComponent {
		t.Errorf("row 14: fda_premarket on a COMPONENT is an error: %v", got)
	}
	if got := validateConfig(t, component(with(emptyMD(), func(md *medicalDeviceModel) { md.FdaPremarket = sv("DISABLED") }))); len(got) != 1 {
		t.Errorf("row 14: DISABLED too: %v", got)
	}
	if got := validateConfig(t, component(with(emptyMD(), func(md *medicalDeviceModel) { md.FdaPremarket, md.SbomRecipe = sv("ENABLED"), sv("fda") }))); len(got) != 2 {
		t.Errorf("row 14: fda_premarket and sbom_recipe on a COMPONENT are both refused: %v", got)
	}
	got := validateConfig(t, component(with(emptyMD(), func(md *medicalDeviceModel) { md.SbomRecipe = sv("fda") })))
	if len(got) != 2 || got[0] != fdaPremarketOnComponent || got[1] != sbomRecipeNeedsFdaPremarket {
		t.Errorf("sbom_recipe alone on a COMPONENT: rule 7 and the requires check: %v", got)
	}
	// Row 14: device answers only on a COMPONENT are accepted.
	if got := validateConfig(t, component(with(profileMD(), func(md *medicalDeviceModel) { md.EndOfLife = sv("2031-01-01") }))); len(got) != 0 {
		t.Errorf("row 14: device answers only on a COMPONENT are no error: %v", got)
	}
	// The requires check on a PRODUCT.
	if got := validateConfig(t, product(with(profileMD(), func(md *medicalDeviceModel) { md.SbomRecipe = sv("fda") }))); len(got) != 1 || got[0] != sbomRecipeNeedsFdaPremarket {
		t.Errorf("sbom_recipe without fda_premarket is an error: %v", got)
	}
	if got := validateConfig(t, product(with(profileMD(), func(md *medicalDeviceModel) { md.FdaPremarket, md.SbomRecipe = sv("ENABLED"), sv("fda") }))); len(got) != 0 {
		t.Errorf("a PRODUCT with fda_premarket and sbom_recipe is valid: %v", got)
	}
	if got := validateConfig(t, product(nil)); len(got) != 0 {
		t.Errorf("no block, no error: %v", got)
	}
	// Unknown values are not refused (checked again once known).
	if got := validateConfig(t, componentModel{Name: sv("p1"), Type: types.StringUnknown(),
		MedicalDevice: with(emptyMD(), func(md *medicalDeviceModel) { md.FdaPremarket = sv("ENABLED") })}); len(got) != 0 {
		t.Errorf("an unknown type is not refused: %v", got)
	}
	if got := validateConfig(t, product(with(emptyMD(), func(md *medicalDeviceModel) {
		md.FdaPremarket, md.SbomRecipe = types.StringUnknown(), sv("fda")
	}))); len(got) != 0 {
		t.Errorf("an unknown fda_premarket is not refused: %v", got)
	}
}

func TestMedicalDeviceReadManagesOnlyWhatTheStateHolds(t *testing.T) {
	plan := with(emptyMD(), func(md *medicalDeviceModel) {
		md.IssuingAgency, md.UdiBearing = sv("GS1"), types.BoolValue(true)
		md.BrandName, md.CompanyName, md.GmdnCode = sv("Acme Pump"), sv("Acme Corp"), sv("12345")
	})
	m := product(plan)
	in := m.toSpec().Components[0].MedicalDevice
	if in.DeviceSupportWindow != nil || in.ClearDeviceSupportWindow != nil || in.FdaPremarket != nil || in.SbomRecipe != nil {
		t.Errorf("nothing retracted is sent: %+v", in)
	}
	stub := withExport(profileExport(), func(e *rearm.CatalogMedicalDeviceInput) {
		e.DeviceSupportWindow = &rearm.CatalogDeviceSupportWindowInput{Eos: ptr("2030-01-31"), Eol: ptr("2032-12-31")}
		e.FdaPremarket, e.SbomRecipe = ptr(rearm.PackageKindStateEnabled), ptr("fda")
	})
	got := readMedicalDevice(plan, stub)
	assertSameBlock(t, got, plan)
	if !got.EndOfSupport.IsNull() || !got.EndOfLife.IsNull() || !got.FdaPremarket.IsNull() || !got.SbomRecipe.IsNull() {
		t.Errorf("window, fda_premarket and sbom_recipe stay null: %+v", got)
	}
}

func TestMedicalDeviceReadsWhatTheStateHolds(t *testing.T) {
	prior := with(emptyMD(), func(md *medicalDeviceModel) { md.EndOfSupport, md.FdaPremarket = sv("2030-01-31"), sv("ENABLED") })
	stub := withExport(profileExport(), func(e *rearm.CatalogMedicalDeviceInput) {
		e.DeviceSupportWindow = &rearm.CatalogDeviceSupportWindowInput{Eos: ptr("2031-06-30"), Eol: ptr("2033-01-01")}
		e.FdaPremarket, e.SbomRecipe = ptr(rearm.PackageKindStateDisabled), ptr("fda")
	})
	got := readMedicalDevice(prior, stub)
	want := with(profileMD(), func(md *medicalDeviceModel) { md.EndOfSupport, md.FdaPremarket = sv("2031-06-30"), sv("DISABLED") })
	assertSameBlock(t, got, want)
	if got := readMedicalDevice(nil, stub); got != nil {
		t.Errorf("a null block over a full export stays null: %+v", got)
	}
}

func TestMedicalDeviceSwitchOffKeepsTheFdaPart(t *testing.T) {
	state := with(profileMD(), func(md *medicalDeviceModel) { md.FdaPremarket, md.SbomRecipe = sv("ENABLED"), sv("fda") })
	changed := withExport(profileExport(), func(e *rearm.CatalogMedicalDeviceInput) { e.IssuingAgency = ptr(rearm.IssuingAgencyIccbba) })
	got := readMedicalDevice(state, changed)
	want := with(state, func(md *medicalDeviceModel) { md.IssuingAgency = sv("ICCBBA") })
	assertSameBlock(t, got, want)
	if got := readMedicalDevice(nil, nil); got != nil {
		t.Errorf("no block in the export (a NONE component) over a null block stays null: %+v", got)
	}
}

// TestMedicalDeviceReadEqualsPlanAfterApply is table 3.6a: one case per row that applies, the plan built from
// the row's configuration (udi_bearing false when unset), the row's post-apply export as the stub.
func TestMedicalDeviceReadEqualsPlanAfterApply(t *testing.T) {
	enabled, disabled := ptr(rearm.PackageKindStateEnabled), ptr(rearm.PackageKindStateDisabled)
	fdaRow := with(profileMD(), func(md *medicalDeviceModel) { md.FdaPremarket, md.SbomRecipe = sv("ENABLED"), sv("fda") })
	fdaExport := withExport(profileExport(), func(e *rearm.CatalogMedicalDeviceInput) { e.FdaPremarket, e.SbomRecipe = enabled, ptr("fda") })
	cases := []struct {
		row  string
		plan *medicalDeviceModel
		stub *rearm.CatalogMedicalDeviceInput
	}{
		{"1: none, NONE component", nil, nil},
		{"2, 3: none, kept profile not read", nil, nil},
		{"2, 3: none over a device block", nil, fdaExport},
		{"4: udi_bearing false, no stored profile", emptyMD(), nil},
		{"5: profile and a window date", with(profileMD(), func(md *medicalDeviceModel) { md.EndOfSupport = sv("2030-01-31") }),
			withExport(profileExport(), func(e *rearm.CatalogMedicalDeviceInput) {
				e.DeviceSupportWindow = &rearm.CatalogDeviceSupportWindowInput{Eos: ptr("2030-01-31")}
			})},
		{"6: udi_bearing false over the stored empty profile", emptyMD(), &rearm.CatalogMedicalDeviceInput{UdiBearing: ptr(false)}},
		{"7-10: profile, ENABLED, recipe", fdaRow, fdaExport},
		{"7-10: profile, ENABLED, no recipe configured", with(fdaRow, func(md *medicalDeviceModel) { md.SbomRecipe = types.StringNull() }), fdaExport},
		{"11: profile, DISABLED", with(profileMD(), func(md *medicalDeviceModel) { md.FdaPremarket = sv("DISABLED") }),
			withExport(profileExport(), func(e *rearm.CatalogMedicalDeviceInput) { e.FdaPremarket, e.SbomRecipe = disabled, ptr("row-recipe") })},
		{"12: ENABLED only, udi_bearing defaulted", with(emptyMD(), func(md *medicalDeviceModel) { md.FdaPremarket = sv("ENABLED") }),
			&rearm.CatalogMedicalDeviceInput{FdaPremarket: enabled, SbomRecipe: ptr("fda-default")}},
		{"13: profile, DISABLED kept while off", with(profileMD(), func(md *medicalDeviceModel) { md.FdaPremarket = sv("DISABLED") }), profileExport()},
		{"13: DISABLED only while off, no block", with(emptyMD(), func(md *medicalDeviceModel) { md.FdaPremarket = sv("DISABLED") }), nil},
		{"14: profile only, COMPONENT", profileMD(), profileExport()},
		{"15: as 7-10, key without ADMIN (nothing written)", fdaRow, fdaExport},
		{"15: as 12, key without ADMIN", with(emptyMD(), func(md *medicalDeviceModel) { md.FdaPremarket = sv("ENABLED") }),
			&rearm.CatalogMedicalDeviceInput{FdaPremarket: enabled}},
		{"16: end_of_support only, a stored eol", with(emptyMD(), func(md *medicalDeviceModel) { md.EndOfSupport = sv("2030-01-31") }),
			&rearm.CatalogMedicalDeviceInput{UdiBearing: ptr(false),
				DeviceSupportWindow: &rearm.CatalogDeviceSupportWindowInput{Eos: ptr("2030-01-31"), Eol: ptr("2029-12-31")}}},
		{"17: brand_name Acme over a stored ' Acme '", with(emptyMD(), func(md *medicalDeviceModel) { md.BrandName = sv("Acme") }),
			&rearm.CatalogMedicalDeviceInput{UdiBearing: ptr(false), GudidDefaults: &rearm.GudidDefaultsInput{BrandName: ptr("Acme")}}},
		{"18: a clean brand_name over a stored C1 value", with(profileMD(), func(md *medicalDeviceModel) { md.BrandName = sv("Clean Brand") }),
			withExport(profileExport(), func(e *rearm.CatalogMedicalDeviceInput) {
				e.GudidDefaults = &rearm.GudidDefaultsInput{BrandName: ptr("Clean Brand"), CompanyName: ptr("Acme Corp"), GmdnCode: ptr("12345")}
			})},
	}
	for _, c := range cases {
		t.Run(c.row, func(t *testing.T) {
			assertSameBlock(t, readMedicalDevice(c.plan, c.stub), c.plan)
		})
	}
}

func createWith(t *testing.T, f *fakeCatalogServer, plan componentModel) (*resource.CreateResponse, schema.Schema) {
	t.Helper()
	r := f.start(t)
	s := componentSchema(t)
	resp := &resource.CreateResponse{State: tfsdk.State{Schema: s, Raw: nullRaw(s)}}
	r.Create(context.Background(), resource.CreateRequest{Plan: tfsdk.Plan{Schema: s, Raw: rawOf(t, s, &plan)}}, resp)
	return resp, s
}

func appliedBlock(t *testing.T, f *fakeCatalogServer) map[string]any {
	t.Helper()
	if len(f.applied) != 1 {
		t.Fatalf("one apply, got %d", len(f.applied))
	}
	md, _ := f.applied[0]["components"].([]any)[0].(map[string]any)["medicalDevice"].(map[string]any)
	return md
}

// Row 12 end to end through Create: the wiring of read to readMedicalDevice, not only the helper.
func TestMedicalDeviceCreateRow12(t *testing.T) {
	f := &fakeCatalogServer{afterApply: exportComponent("PRODUCT", map[string]any{
		"issuingAgency": nil, "udiBearing": nil, "gudidDefaults": nil, "deviceSupportWindow": nil,
		"fdaPremarket": "ENABLED", "sbomRecipe": "fda-default"})}
	plan := product(with(emptyMD(), func(md *medicalDeviceModel) { md.FdaPremarket = sv("ENABLED") }))
	resp, _ := createWith(t, f, plan)
	if resp.Diagnostics.HasError() {
		t.Fatalf("row 12 applies: %v", resp.Diagnostics)
	}
	sent := appliedBlock(t, f)
	if sent["fdaPremarket"] != "ENABLED" || sent["udiBearing"] != false || sent["issuingAgency"] != nil || sent["sbomRecipe"] != nil {
		t.Errorf("the block sent: %v", sent)
	}
	for _, k := range []string{"gudidDefaults", "deviceSupportWindow"} {
		if _, ok := sent[k]; ok {
			t.Errorf("%s is not sent: %v", k, sent)
		}
	}
	var got componentModel
	if d := resp.State.Get(context.Background(), &got); d.HasError() {
		t.Fatal(d)
	}
	assertSameBlock(t, got.MedicalDevice, plan.MedicalDevice)
}

// The 3.6a rows marked apply ERROR: the diagnostic is an error and no state is set.
func TestMedicalDeviceApplyErrorRowsSetNoState(t *testing.T) {
	for _, c := range []struct {
		row, sentence string
		md            *medicalDeviceModel
	}{
		{"1, 2, 3: a block, device_class not MEDICAL", "medicalDevice needs a medical device class", profileMD()},
		{"13: ENABLED while FDA premarket is off", "FDA premarket is off for this organization",
			with(profileMD(), func(md *medicalDeviceModel) { md.FdaPremarket = sv("ENABLED") })},
		{"19: an fda_premarket from before the switch went off", "FDA premarket is off for this organization",
			with(profileMD(), func(md *medicalDeviceModel) { md.FdaPremarket, md.SbomRecipe = sv("ENABLED"), sv("fda") })},
	} {
		t.Run(c.row, func(t *testing.T) {
			f := &fakeCatalogServer{applyError: c.sentence, component: exportComponent("PRODUCT", nil)}
			resp, _ := createWith(t, f, product(c.md))
			if !resp.Diagnostics.HasError() {
				t.Fatal("the apply is an error")
			}
			if e := resp.Diagnostics.Errors()[0]; e.Summary() != "ReARM rejected the component" || !strings.Contains(e.Detail(), c.sentence) {
				t.Errorf("the error names ReARM's sentence: %s / %s", e.Summary(), e.Detail())
			}
			if !resp.State.Raw.IsNull() {
				t.Error("no state is set")
			}
		})
	}
}

func readWith(t *testing.T, f *fakeCatalogServer, state componentModel) componentModel {
	t.Helper()
	r := f.start(t)
	s := componentSchema(t)
	raw := rawOf(t, s, &state)
	resp := &resource.ReadResponse{State: tfsdk.State{Schema: s, Raw: raw}}
	r.Read(context.Background(), resource.ReadRequest{State: tfsdk.State{Schema: s, Raw: raw}}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var got componentModel
	if d := resp.State.Get(context.Background(), &got); d.HasError() {
		t.Fatal(d)
	}
	return got
}

func TestMedicalDeviceRefresh(t *testing.T) {
	t.Run("17: a stored ' Acme ' reads as ' Acme '", func(t *testing.T) {
		f := &fakeCatalogServer{component: exportComponent("PRODUCT", map[string]any{"udiBearing": false,
			"gudidDefaults": map[string]any{"brandName": " Acme "}})}
		got := readWith(t, f, product(with(emptyMD(), func(md *medicalDeviceModel) { md.BrandName = sv("Acme") })))
		if got.MedicalDevice.BrandName.ValueString() != " Acme " {
			t.Errorf("the stored value is read, so the plan shows the change: %v", got.MedicalDevice.BrandName)
		}
	})
	t.Run("end_of_support over an export with no window reads null", func(t *testing.T) {
		f := &fakeCatalogServer{component: exportComponent("PRODUCT", map[string]any{"udiBearing": false})}
		got := readWith(t, f, product(with(emptyMD(), func(md *medicalDeviceModel) { md.EndOfSupport = sv("2030-01-31") })))
		if !got.MedicalDevice.EndOfSupport.IsNull() {
			t.Errorf("the drift is shown: %v", got.MedicalDevice.EndOfSupport)
		}
	})
	t.Run("a state block over an export with no block reads as the empty block", func(t *testing.T) {
		f := &fakeCatalogServer{component: exportComponent("PRODUCT", nil)}
		got := readWith(t, f, product(profileMD()))
		assertSameBlock(t, got.MedicalDevice, emptyMD())
	})
	t.Run("FDA drift", func(t *testing.T) {
		f := &fakeCatalogServer{component: exportComponent("PRODUCT", map[string]any{"udiBearing": false,
			"fdaPremarket": "DISABLED", "sbomRecipe": "other"})}
		got := readWith(t, f, product(with(emptyMD(), func(md *medicalDeviceModel) { md.FdaPremarket, md.SbomRecipe = sv("ENABLED"), sv("fda") })))
		if got.MedicalDevice.FdaPremarket.ValueString() != "DISABLED" || got.MedicalDevice.SbomRecipe.ValueString() != "other" {
			t.Errorf("the export's FDA part is read: %v %v", got.MedicalDevice.FdaPremarket, got.MedicalDevice.SbomRecipe)
		}
	})
	t.Run("switch off: the state's FDA part is kept", func(t *testing.T) {
		f := &fakeCatalogServer{component: exportComponent("PRODUCT", map[string]any{"issuingAgency": "GS1", "udiBearing": true,
			"gudidDefaults": map[string]any{"brandName": "Acme Pump", "companyName": "Acme Corp", "gmdnCode": "12345"}})}
		state := with(profileMD(), func(md *medicalDeviceModel) { md.FdaPremarket, md.SbomRecipe = sv("ENABLED"), sv("fda") })
		got := readWith(t, f, product(state))
		assertSameBlock(t, got.MedicalDevice, state)
	})
}

func TestMedicalDeviceImportReadsNoBlock(t *testing.T) {
	f := &fakeCatalogServer{component: exportComponent("PRODUCT", map[string]any{"issuingAgency": "GS1", "udiBearing": true,
		"gudidDefaults":       map[string]any{"brandName": "Acme Pump"},
		"deviceSupportWindow": map[string]any{"eos": "2030-01-31", "eol": "2032-12-31"},
		"fdaPremarket":        "ENABLED", "sbomRecipe": "fda"})}
	r := f.start(t)
	s := componentSchema(t)
	resp := &resource.ImportStateResponse{State: tfsdk.State{Schema: s, Raw: nullRaw(s)}}
	r.ImportState(context.Background(), resource.ImportStateRequest{ID: "p1"}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var imported componentModel
	if d := resp.State.Get(context.Background(), &imported); d.HasError() {
		t.Fatal(d)
	}
	got := readWith(t, f, imported)
	if got.Name.ValueString() != "p1" || got.ID.ValueString() != "p1" {
		t.Errorf("name and id are p1: %v %v", got.Name, got.ID)
	}
	if got.MedicalDevice != nil {
		t.Errorf("medical_device is null in state after an import: %+v", got.MedicalDevice)
	}
}

// Re-apply after a UI follow with a key without product ADMIN (round 7): refused whole, no state set.
func TestMedicalDeviceUpdateRefusedKeepsState(t *testing.T) {
	sentence := "FDA premarket settings for p1 need a product administrator: an administrator of p1 or of the organization completes this step"
	f := &fakeCatalogServer{applyError: sentence, component: exportComponent("PRODUCT", nil)}
	r := f.start(t)
	s := componentSchema(t)
	md := with(profileMD(), func(md *medicalDeviceModel) { md.FdaPremarket = sv("ENABLED") })
	state := product(md)
	state.VersionSchema = sv("semver")
	plan := product(md)
	plan.VersionSchema = sv("YY.0M.Micro")
	prior := rawOf(t, s, &state)
	resp := &resource.UpdateResponse{State: tfsdk.State{Schema: s, Raw: prior}}
	r.Update(context.Background(), resource.UpdateRequest{
		Plan:  tfsdk.Plan{Schema: s, Raw: rawOf(t, s, &plan)},
		State: tfsdk.State{Schema: s, Raw: prior}}, resp)
	if !resp.Diagnostics.HasError() {
		t.Fatal("the update is an error")
	}
	if e := resp.Diagnostics.Errors()[0]; e.Summary() != "ReARM rejected the component" || !strings.Contains(e.Detail(), sentence) {
		t.Errorf("the error holds the product step's sentence: %s / %s", e.Summary(), e.Detail())
	}
	if !resp.State.Raw.Equal(prior) {
		t.Error("no state is set: the prior state stands")
	}
	if sent := appliedBlock(t, f); sent["fdaPremarket"] != "ENABLED" {
		t.Errorf("the configured fda_premarket is sent on every apply: %v", sent)
	}
}
