data "piratetm_tariff" "cp" {
  service    = "kubernetes"
  min_cpu    = 2
  min_ram_mb = 4096
}

data "piratetm_tariff" "worker" {
  service    = "kubernetes"
  min_cpu    = 4
  min_ram_mb = 8192
}

resource "piratetm_kubernetes_cluster" "prod" {
  name = "prod"

  control_plane = {
    tariff_id = data.piratetm_tariff.cp.id
    count     = 3
  }

  pools = {
    web = {
      tariff_id = data.piratetm_tariff.worker.id
      count     = 3
      labels    = { tier = "web" }
    }
    batch = {
      tariff_id = data.piratetm_tariff.worker.id
      count     = 1
      taints    = ["batch=true:NoSchedule"]
      cpu_share = 50
    }
  }
}

resource "local_sensitive_file" "kubeconfig" {
  content  = piratetm_kubernetes_cluster.prod.kubeconfig
  filename = "${path.module}/kubeconfig.yaml"
}
