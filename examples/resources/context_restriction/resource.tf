locals {
  // replace with your organization ID
  org_id = "7f284df8-ac74-42d5-9fad-ab23f731e475"
}

resource "circleci_context" "example" {
  name = "example"
  owner = {
    id   = local.org_id
    type = "organization"
  }
}

// only these projects may use the context
resource "circleci_context_restriction" "project" {
  for_each = toset([
    "405d8375-3514-403b-8c43-83ae74cfe0e9",
    "9ce33d42-1c5f-4c4c-bc0e-9e2a4a3d0d5a",
  ])

  context_id = circleci_context.example.id
  type       = "project"
  value      = each.value
}

// and only pipelines on main, or on a release tag, without SSH reruns
resource "circleci_context_restriction" "expression" {
  context_id = circleci_context.example.id
  type       = "expression"
  value      = "(pipeline.git.branch == \"main\" or pipeline.git.tag matches /v[0-9]+\\.[0-9]+\\.[0-9]+/) and not job.ssh.enabled"
}
