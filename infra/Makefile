.PHONY: fmt validate cli-check ansible-check

fmt:
	terraform -chdir=terraform fmt -recursive

validate:
	terraform -chdir=terraform init -backend=false
	terraform -chdir=terraform validate

cli-check:
	bash cli/check.sh

ansible-check:
	bash ansible/run.sh -i inventory.example.ini playbooks/base.yml --syntax-check
	bash ansible/run.sh -i inventory.example.ini playbooks/benchmark.yml --syntax-check
