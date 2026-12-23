variable "vm_name" {
  type    = string
  default = "itmo-vkr-bench"
}

variable "availability_zone" {
  type = string
}

variable "compute_flavor" {
  type    = string
  default = "STD2-8-16"
}

variable "key_pair_name" {
  type = string
}

variable "network_name" {
  type = string
}

variable "security_group_names" {
  type    = list(string)
  default = ["default", "ssh"]
}

variable "image_id" {
  type    = string
  default = ""
}

variable "volume_size" {
  type    = number
  default = 30
}

variable "volume_type" {
  type    = string
  default = "ceph-ssd"
}
