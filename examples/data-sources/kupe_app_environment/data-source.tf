data "kupe_app_environment" "production" {
  app  = "shop"
  name = "production"
}

output "shop_address" {
  value = data.kupe_app_environment.production.address
}

output "shop_active_release" {
  value = data.kupe_app_environment.production.active_release
}
