terraform {
  required_version = ">= 1.5.0"

  required_providers {
    vkcs = {
      source  = "vk-cs/vkcs"
      version = "~> 0.9"
    }
  }
}

provider "vkcs" {}
