.PHONY: fmt validate cli-check ansible-check

fmt:
	terraform -chdir=terraform fmt -recursive

validate:
	terraform -chdir=terraform init -backend=false
	terraform -chdir=terraform validate

cli-check:
	bash cli/check.sh

ansible-check:
	ansible-playbook -i ansible/inventory.example.ini ansible/playbooks/base.yml --syntax-check
	ansible-playbook -i ansible/inventory.example.ini ansible/playbooks/benchmark.yml --syntax-check
