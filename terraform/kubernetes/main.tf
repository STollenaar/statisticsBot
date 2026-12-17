locals {
  name = "statisticsbot"
}

resource "kubernetes_service_v1" "statisticsbot" {
  metadata {
    name      = "statisticsbot"
    namespace = data.terraform_remote_state.kubernetes_cluster.outputs.discordbots.namespace.metadata.0.name
  }
  spec {
    selector = {
      "app" = local.name
    }
    port {
      name        = "router"
      target_port = 8080
      port        = 80
    }
    # Read-only DuckDB server. ClusterIP only: the token is the sole thing in
    # front of the whole message history, so it is not for an Ingress.
    port {
      name        = "quack"
      target_port = 9494
      port        = 9494
    }
  }
}

resource "kubernetes_persistent_volume_claim_v1" "statisticsbot" {
  metadata {
    name      = "statisticsbot"
    namespace = data.terraform_remote_state.kubernetes_cluster.outputs.discordbots.namespace.metadata.0.name
  }
  spec {
    access_modes = ["ReadWriteOnce"]
    volume_name = "pvc-9f813513-1e6d-4761-a55e-529769e1d3bc"
    resources {
      requests = {
        "storage" = "3Gi"
      }
    }
  }
}
