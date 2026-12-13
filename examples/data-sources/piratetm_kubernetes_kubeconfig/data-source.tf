data "piratetm_kubernetes_kubeconfig" "prod" {
  cluster_id = piratetm_kubernetes_cluster.prod.id
}
