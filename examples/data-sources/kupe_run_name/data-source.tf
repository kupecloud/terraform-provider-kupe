data "kupe_run_name" "shop" {
  name = "example-shop"
}

output "shop_hostname" {
  value = data.kupe_run_name.shop.hostname
}
