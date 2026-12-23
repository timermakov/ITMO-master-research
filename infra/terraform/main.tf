data "vkcs_images_image" "ubuntu" {
  visibility = "public"
  default    = true

  properties = {
    mcs_os_distro  = "ubuntu"
    mcs_os_version = "24.04"
  }
}

data "vkcs_networking_network" "existing" {
  name = var.network_name
}

data "vkcs_networking_secgroup" "selected" {
  for_each = toset(var.security_group_names)
  name     = each.value
}

resource "vkcs_compute_instance" "bench" {
  name              = var.vm_name
  availability_zone = var.availability_zone
  flavor_name       = var.compute_flavor
  key_pair          = var.key_pair_name
  security_group_ids = [
    for name in var.security_group_names : data.vkcs_networking_secgroup.selected[name].id
  ]

  block_device {
    uuid                  = var.image_id != "" ? var.image_id : data.vkcs_images_image.ubuntu.id
    source_type           = "image"
    destination_type      = "volume"
    volume_type           = var.volume_type
    volume_size           = var.volume_size
    boot_index            = 0
    delete_on_termination = true
  }

  network {
    uuid = data.vkcs_networking_network.existing.id
  }

  metadata = {
    managed_by = "terraform"
  }

  tags = ["itmo-vkr"]

  lifecycle {
    prevent_destroy = true
  }
}
