data "kupe_app" "shop" {
  name = "shop"
}

output "shop_phase" {
  value = data.kupe_app.shop.phase
}
