resource "piratetm_project" "staging" {
  name        = "staging"
  description = "Pre-production environment"
}

# Resources of the project name it explicitly.
resource "piratetm_ssh_key" "ci" {
  project_id = piratetm_project.staging.id
  name       = "ci"
  public_key = file("~/.ssh/id_ed25519.pub")
}
