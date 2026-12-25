package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	rearm "github.com/relizaio/rearm-client-go"
)

// FDAW-506 (FDAW-158 part 4): the medical_device block of rearm_component, the CATALOG medicalDevice block.

// medicalDeviceModel is the medical_device block. It declares the device profile whole (issuing_agency,
// udi_bearing and the GUDID strings); the window dates and the FDA part are sent only when configured.
type medicalDeviceModel struct {
	IssuingAgency types.String `tfsdk:"issuing_agency"`
	UdiBearing    types.Bool   `tfsdk:"udi_bearing"`
	BrandName     types.String `tfsdk:"brand_name"`
	CompanyName   types.String `tfsdk:"company_name"`
	GmdnCode      types.String `tfsdk:"gmdn_code"`
	EndOfSupport  types.String `tfsdk:"end_of_support"`
	EndOfLife     types.String `tfsdk:"end_of_life"`
	FdaPremarket  types.String `tfsdk:"fda_premarket"`
	SbomRecipe    types.String `tfsdk:"sbom_recipe"`
}

const (
	sbomRecipeNeedsFdaPremarket = "sbom_recipe needs fda_premarket"
	fdaPremarketOnComponent     = "fda_premarket applies to a PRODUCT; set it on the product that ships this component, or in the UI"
)

func enumStrings[T ~string](all []T) []string {
	out := make([]string, len(all))
	for i, v := range all {
		out[i] = string(v)
	}
	return out
}

func medicalDeviceAttribute() schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Optional: true,
		Description: "The component's Medical device setup (a CATALOG medicalDevice block; device_class must be " +
			"MEDICAL_UNTRACKED or MEDICAL_TRACKED). The block declares the device profile whole: issuing_agency, " +
			"udi_bearing and the GUDID strings left out are cleared on apply. Removing the block leaves ReARM's setup " +
			"alone. terraform import reads no medical_device block.",
		Attributes: map[string]schema.Attribute{
			"issuing_agency": schema.StringAttribute{Optional: true,
				Description: "UDI issuing agency: GS1, HIBCC or ICCBBA.",
				Validators:  []validator.String{enumValidator{allowed: enumStrings(rearm.AllIssuingAgency)}}},
			"udi_bearing": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				Description: "Whether the device carries a UDI. False when unset."},
			"brand_name": schema.StringAttribute{Optional: true, Description: "GUDID brand name default. " + gudidTextValidator{}.Description(context.Background()) + ".",
				Validators: []validator.String{gudidTextValidator{}}},
			"company_name": schema.StringAttribute{Optional: true, Description: "GUDID company name default. " + gudidTextValidator{}.Description(context.Background()) + ".",
				Validators: []validator.String{gudidTextValidator{}}},
			"gmdn_code": schema.StringAttribute{Optional: true, Description: "GUDID GMDN code default. " + gudidTextValidator{}.Description(context.Background()) + ".",
				Validators: []validator.String{gudidTextValidator{}}},
			"end_of_support": schema.StringAttribute{Optional: true,
				Description: "Device support window: end of support (last security update), YYYY-MM-DD. Sent only when set.",
				Validators:  []validator.String{dateValidator{}}},
			"end_of_life": schema.StringAttribute{Optional: true,
				Description: "Device support window: end of life (last sale date), YYYY-MM-DD. Sent only when set.",
				Validators:  []validator.String{dateValidator{}}},
			"fda_premarket": schema.StringAttribute{Optional: true,
				Description: "ReARM Pro, PRODUCT only: the product's own FDA premarket answer, ENABLED or DISABLED. Sent only when set.",
				Validators:  []validator.String{enumValidator{allowed: enumStrings(rearm.AllPackageKindState)}}},
			"sbom_recipe": schema.StringAttribute{Optional: true,
				Description: "ReARM Pro, PRODUCT only: the SBOM recipe (an SBOM profile name) the product's FDA package names. Needs fda_premarket."},
		},
	}
}

// toInput is the CATALOG medicalDevice block for a configured medical_device; nil sends no block.
func (md *medicalDeviceModel) toInput() *rearm.CatalogMedicalDeviceInput {
	if md == nil {
		return nil
	}
	udi := !md.UdiBearing.IsNull() && !md.UdiBearing.IsUnknown() && md.UdiBearing.ValueBool()
	in := &rearm.CatalogMedicalDeviceInput{
		IssuingAgency: optEnum[rearm.IssuingAgency](md.IssuingAgency),
		UdiBearing:    &udi,
		FdaPremarket:  optEnum[rearm.PackageKindState](md.FdaPremarket),
		SbomRecipe:    optString(md.SbomRecipe),
	}
	brand, company, gmdn := optString(md.BrandName), optString(md.CompanyName), optString(md.GmdnCode)
	if brand != nil || company != nil || gmdn != nil {
		in.GudidDefaults = &rearm.GudidDefaultsInput{BrandName: brand, CompanyName: company, GmdnCode: gmdn}
	}
	eos, eol := optString(md.EndOfSupport), optString(md.EndOfLife)
	if eos != nil || eol != nil {
		in.DeviceSupportWindow = &rearm.CatalogDeviceSupportWindowInput{Eos: eos, Eol: eol}
	}
	return in
}

// readMedicalDevice is the only place the block is read (ARCH FDAW-158 r9 3.6, read rule). prior is the model
// being refreshed (the plan after an apply, the state on a refresh); got is the export's block, nil when the
// export has none. A null prior block stays null. Otherwise the block is always an object: the profile and
// window come from the export, an unconfigured window date stays null, and the FDA part keeps prior's values
// when the export has no FDA part (FDA premarket off, or no own answer).
func readMedicalDevice(prior *medicalDeviceModel, got *rearm.CatalogMedicalDeviceInput) *medicalDeviceModel {
	if prior == nil {
		return nil
	}
	out := &medicalDeviceModel{
		IssuingAgency: types.StringNull(), UdiBearing: types.BoolValue(false),
		BrandName: types.StringNull(), CompanyName: types.StringNull(), GmdnCode: types.StringNull(),
		EndOfSupport: types.StringNull(), EndOfLife: types.StringNull(),
		FdaPremarket: types.StringNull(), SbomRecipe: types.StringNull(),
	}
	if got == nil {
		got = &rearm.CatalogMedicalDeviceInput{}
	}
	out.IssuingAgency = strOrNull(got.IssuingAgency)
	if got.UdiBearing != nil {
		out.UdiBearing = types.BoolValue(*got.UdiBearing)
	}
	if g := got.GudidDefaults; g != nil {
		out.BrandName, out.CompanyName, out.GmdnCode = strOrNull(g.BrandName), strOrNull(g.CompanyName), strOrNull(g.GmdnCode)
	}
	if w := got.DeviceSupportWindow; w != nil {
		if !prior.EndOfSupport.IsNull() {
			out.EndOfSupport = strOrNull(w.Eos)
		}
		if !prior.EndOfLife.IsNull() {
			out.EndOfLife = strOrNull(w.Eol)
		}
	}
	hasFdaPart := got.FdaPremarket != nil
	if !prior.FdaPremarket.IsNull() {
		out.FdaPremarket = prior.FdaPremarket
		if hasFdaPart {
			out.FdaPremarket = strOrNull(got.FdaPremarket)
		}
	}
	if !prior.SbomRecipe.IsNull() {
		out.SbomRecipe = prior.SbomRecipe
		if hasFdaPart {
			out.SbomRecipe = strOrNull(got.SbomRecipe)
		}
	}
	return out
}

// medicalDeviceConfigProblem is one refusal of ValidateConfig for the block.
type medicalDeviceConfigProblem struct {
	attribute string
	detail    string
}

// medicalDeviceConfigProblems holds rule 7 (no FDA part on a COMPONENT) and the requires check (sbom_recipe
// needs fda_premarket). An unknown value is not refused: it is checked again once known.
func medicalDeviceConfigProblems(componentType types.String, md *medicalDeviceModel) []medicalDeviceConfigProblem {
	if md == nil {
		return nil
	}
	var out []medicalDeviceConfigProblem
	if !componentType.IsNull() && !componentType.IsUnknown() && componentType.ValueString() == string(rearm.ComponentTypeComponent) {
		if !md.FdaPremarket.IsNull() && !md.FdaPremarket.IsUnknown() {
			out = append(out, medicalDeviceConfigProblem{"fda_premarket", fdaPremarketOnComponent})
		}
		if !md.SbomRecipe.IsNull() && !md.SbomRecipe.IsUnknown() {
			out = append(out, medicalDeviceConfigProblem{"sbom_recipe", fdaPremarketOnComponent})
		}
	}
	if !md.SbomRecipe.IsNull() && !md.SbomRecipe.IsUnknown() && md.FdaPremarket.IsNull() {
		out = append(out, medicalDeviceConfigProblem{"sbom_recipe", sbomRecipeNeedsFdaPremarket})
	}
	return out
}

var _ resource.ResourceWithValidateConfig = &componentResource{}

// ValidateConfig refuses at plan what ReARM would refuse for the medical_device block: the FDA part on a
// COMPONENT (rule 7) and a sbom_recipe without fda_premarket.
func (r *componentResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var typ types.String
	var block types.Object
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("type"), &typ)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("medical_device"), &block)...)
	if resp.Diagnostics.HasError() || block.IsNull() || block.IsUnknown() {
		return
	}
	var md medicalDeviceModel
	resp.Diagnostics.Append(block.As(ctx, &md, basetypes.ObjectAsOptions{})...)
	if resp.Diagnostics.HasError() {
		return
	}
	for _, p := range medicalDeviceConfigProblems(typ, &md) {
		resp.Diagnostics.AddAttributeError(path.Root("medical_device").AtName(p.attribute), "Invalid medical_device", p.detail)
	}
}

// enumValidator refuses a value that is not one of allowed (hand-written: the provider adds no validators module).
type enumValidator struct{ allowed []string }

var _ validator.String = enumValidator{}

func (v enumValidator) Description(context.Context) string {
	return "one of " + strings.Join(v.allowed, ", ")
}

func (v enumValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v enumValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	for _, a := range v.allowed {
		if req.ConfigValue.ValueString() == a {
			return
		}
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Invalid value",
		fmt.Sprintf("%s must be one of %s", req.Path.String(), strings.Join(v.allowed, ", ")))
}

// datePattern is the CATALOG date form, YYYY-MM-DD.
var datePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// dateValidator refuses a window date that is not YYYY-MM-DD.
type dateValidator struct{}

var _ validator.String = dateValidator{}

func (dateValidator) Description(context.Context) string { return "a date, YYYY-MM-DD" }

func (v dateValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (dateValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if !datePattern.MatchString(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid date",
			fmt.Sprintf("%s must be a date, YYYY-MM-DD; got %q", req.Path.String(), req.ConfigValue.ValueString()))
	}
}
