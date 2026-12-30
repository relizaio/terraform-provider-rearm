resource "rearm_component" "api" {
  name                      = "payments-api"
  type                      = "COMPONENT"
  version_schema            = "semver"
  feature_branch_versioning = "Branch.Micro"
  vcs_uri                   = "https://github.com/acme/payments-api"
  vcs_type                  = "git"
  nature                    = "SOFTWARE"
}

resource "rearm_component" "platform" {
  name           = "acme-platform"
  type           = "PRODUCT"
  version_schema = "YY.0M.Micro"
}

# A medical product (ReARM 26.12 and up). The medical_device block declares the device profile whole;
# see docs/resources/component.md before adding it to an imported component.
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
    fda_premarket  = "ENABLED"
  }
}
