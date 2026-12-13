data "piratetm_tariff" "db" {
  service = "databases"
  name    = "DB Small"
}

resource "piratetm_database_cluster" "main" {
  name      = "pg-main"
  engine    = "postgresql"
  version   = "17.6"
  tariff_id = data.piratetm_tariff.db.id
  nodes     = 3

  postgresql = {
    synchronous    = true
    database_name  = "app"
    database_owner = "app"
    extensions     = ["pg_trgm"]
  }

  parameters = {
    max_connections = "200"
    work_mem        = "16MB"
  }
}

data "piratetm_database_credentials" "main" {
  cluster_id = piratetm_database_cluster.main.id
}
