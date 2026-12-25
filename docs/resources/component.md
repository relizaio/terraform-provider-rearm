# rearm_component

A ReARM component or product, identified by name within the organization of the API key. Attributes
left unset are not managed by Terraform and keep whatever ReARM has. Backed by the declarative CATALOG
apply and export.

## Example

```hcl
resource "rearm_component" "pump" {
  name         = "acme-infusion-pump"
  type         = "PRODUCT"
  device_class = "MEDICAL_TRACKED"

  medical_device = {
    issuing_agency = "GS1"
    udi_bearing    = true
    brand_name     = "Acme Infusion Pump"
    company_name   = "Acme Medical Inc."
    gmdn_code      = "35000"
    end_of_support = "2031-12-31"
    end_of_life    = "2029-06-30"
    fda_premarket  = "ENABLED"
    sbom_recipe    = "fda"
  }
}
```

## Arguments

See `examples/resources/rearm_component/resource.tf` and the README for the component attributes
(`name`, `type`, `kind`, `version_schema`, `vcs_uri`, `device_class`, ...).

### medical_device (optional block)

The component's Medical device setup, the CATALOG `medicalDevice` block (ReARM 26.12 and up). The
component's `device_class` must be `MEDICAL_UNTRACKED` or `MEDICAL_TRACKED`; ReARM refuses the block on
a `NONE` component.

| Attribute | Values | Sent |
|---|---|---|
| `issuing_agency` | `GS1`, `HIBCC`, `ICCBBA` | as configured; unset clears it |
| `udi_bearing` | bool, `false` when unset | always |
| `brand_name`, `company_name`, `gmdn_code` | GUDID defaults (rule below) | as configured; unset clears it |
| `end_of_support`, `end_of_life` | `YYYY-MM-DD` | only when set; an unset date keeps ReARM's |
| `fda_premarket` | `ENABLED`, `DISABLED` (ReARM Pro, PRODUCT only) | only when set |
| `sbom_recipe` | an SBOM profile name; needs `fda_premarket` (ReARM Pro, PRODUCT only) | only when set |

- **The block declares the profile whole.** `issuing_agency`, `udi_bearing` and the three GUDID strings
  left out of the block are cleared on apply (the window dates are kept). Over a component whose profile was
  set in the UI, a block holding only `fda_premarket` clears the profile: copy the profile attributes into
  the block first. Removing the block leaves ReARM's setup alone; no clear is ever sent.
- **Import.** `terraform import` reads no `medical_device` block: after an import the block is null in
  state, and a configuration that then adds one applies only what it configures. Copy the profile
  attributes from the component's Medical device tab, or from `rearm catalog export --component <name>`,
  into the block before the first apply.
- **GUDID strings.** `brand_name`, `company_name` and `gmdn_code` are 1 to 512 characters counted in
  UTF-16 code units, with no whitespace at either end and no control or format character. A plan refuses any
  other value, because ReARM would refuse it or store it changed. An empty string is refused: leave the
  attribute out instead.
- **COMPONENT entries.** `fda_premarket` and `sbom_recipe` are refused at plan when `type` is
  `COMPONENT`: set them on the product that ships the component, or in the UI. The device answers
  (profile and window) are accepted on a component.
- **FDA premarket off.** While the organization's FDA premarket switch is off, ReARM refuses
  `fda_premarket = "ENABLED"` and any `sbom_recipe`, so a `rearm_component` that configures them cannot be
  applied, also for an unrelated change. A refresh keeps both as the state holds them. Remove the two attributes
  while FDA premarket is off (the stored answer is left alone; removing never sends a clear) and add them back
  once it is on. `fda_premarket = "DISABLED"` with no recipe applies while off.
- **An unchanged answer is not re-run.** An `fda_premarket` (and `sbom_recipe`) equal to the product's stored
  own answer plans no FDA step: it never re-runs the organization's FDA setup, whatever key applies it.
- **An own answer turned into "follow the perspective" in the UI.** A plan does not show it while the
  configuration holds `fda_premarket`. The next apply of the resource sends the answer again and then needs a
  key with product or organization ADMIN: with the usual key it is refused with the product step's sentence
  (`FDA premarket settings for <product> need a product administrator: ...`) until an administrator answers
  question 2 in the Medical device tab, or `fda_premarket` and `sbom_recipe` are removed.

## Import

```
terraform import rearm_component.api payments-api
```
