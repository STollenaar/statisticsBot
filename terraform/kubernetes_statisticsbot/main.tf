locals {
  name  = "statisticsbot"
  image = var.docker_image != null ? var.docker_image : "${data.terraform_remote_state.ecr_repo.outputs.discord_bots_repo.repository_url}:${local.name}-1.1.16-SNAPSHOT-ab8ea54"
}

resource "kubernetes_deployment" "statisticsbot" {
  metadata {
    name      = "statisticsbot"
    namespace = data.terraform_remote_state.kubernetes_cluster.outputs.discordbots.namespace.metadata.0.name
    labels = {
      app = local.name
    }
  }
  spec {
    strategy {
      type = "Recreate"
    }
    selector {
      match_labels = {
        app = local.name
      }
    }
    template {

      metadata {
        annotations = {
          "vault.hashicorp.com/agent-inject" = "true"
          "vault.hashicorp.com/role"         = "internal-app"
          "vault.hashicorp.com/aws-role"     = data.terraform_remote_state.iam_role.outputs.iam.statisticsbot_role.name
          "cache.spicedelver.me/cmtemplate"  = "vault-aws-agent"
        }
        labels = {
          app = local.name
        }
      }
      spec {

        image_pull_secrets {
          name = data.terraform_remote_state.kubernetes_cluster.outputs.discordbots.secret_name
        }
        container {
          image = local.image
          name  = local.name
          env {
            name  = "AWS_REGION"
            value = data.aws_region.current.name
          }
          env {
            name  = "AWS_SHARED_CREDENTIALS_FILE"
            value = "/vault/secrets/aws/credentials"
          }
          env {
            name  = "AWS_PARAMETER_NAME"
            value = "/discord_tokens/${local.name}"
          }
          env {
            name  = "DUCKDB_PATH"
            value = "/duckdb"
          }
          env {
            name = "AWS_HTTP_AUTH_TOKEN"
            value =  "/statisticsbot/auth_token"
          }
        #   env {
        #     name  = "OLLAMA_URL"
        #     value = "ollama.ollama.svc.cluster.local:11434/v1/chat/completions"
        #   }
        #   env {
        #     name  = "OLLAMA_MODEL"
        #     value = "llama3.2:3b"
        #   }

            env {
              name  = "OLLAMA_AUTH_TYPE"
              value = "api_key"
            }
            env {
              name  = "OLLAMA_URL"
              value = "llm.home.spicedelver.me/chat/completions"
            }
            env {
              name  = "OLLAMA_MODEL"
              value = "qwen3.6-35b-a3b"
            }
            env {
              name  = "AWS_OLLAMA_API_KEY"
              value = "/ollama/self_api_key"
            }
          #   env {
          #     name  = "OLLAMA_URL"
          #     value = "llm.ops.bootleg.technology/chat/completions"
          #   }
          #   env {
          #     name  = "OLLAMA_MODEL"
          #     value = "openai/gpt-oss-120b"
          #   }
          #   env {
          #     name  = "AWS_OLLAMA_API_KEY"
          #     value = "/ollama/nint_api_key"
          #   }
          env {
            name  = "ADMIN_USER_ID"
            value = "134337759446958081"
          }
          env {
            name  = "B2_BUCKET"
            value = "stollenaar-discordbots"
          }
          env {
            name  = "B2_REGION"
            value = "ca-east-006"
          }
          env {
            name  = "AWS_B2_KEY_ID"
            value = "/backblaze/${local.name}/key_id"
          }
          env {
            name  = "AWS_B2_APPLICATION_KEY"
            value = "/backblaze/${local.name}/application_key"
          }
          env {
            name  = "AWS_BACKUP_RECIPIENTS"
            value = "/statisticsbot/encryption_public"
          }

          # 0.0.0.0 rather than localhost: the ClusterIP service has to be able
          # to reach it. TLS stays on (the default for a non-local address); the
          # certificate lives beside the database on the PVC, so the fingerprint
          # clients pin survives restarts, and it is logged at startup.
          env {
            name  = "QUACK_LISTEN"
            value = "quack:0.0.0.0:9494"
          }
          env {
            name  = "AWS_QUACK_TOKEN"
            value = "/statisticsbot/quack_token"
          }

          # Every timestamp in the database is UTC, which is invisible in a
          # chart but not in /wrapped, where the hour of the day is written out
          # in words. This is how far the guild's own day runs from UTC.
          env {
            name  = "WRAPPED_UTC_OFFSET"
            value = "-5"
          }

          port {
            container_port = 8080
            name           = "router"
          }
          port {
            container_port = 9494
            name           = "quack"
          }
          volume_mount {
            name       = data.terraform_remote_state.kubernetes.outputs.persistent_volume_claim.metadata.0.name
            mount_path = "/duckdb"
          }
          resources {
            limits = {
                memory = "12Gi"
            }
          }

        }
        volume {
          name = data.terraform_remote_state.kubernetes.outputs.persistent_volume_claim.metadata.0.name
          persistent_volume_claim {
            claim_name = data.terraform_remote_state.kubernetes.outputs.persistent_volume_claim.metadata.0.name
          }
        }
      }
    }
  }
}
