# Инфраструктура стенда

Каталог содержит Terraform для VK Cloud, Ansible для подготовки ВМ и проверку OpenStack CLI. Kubernetes и ArgoCD не используются.

## Безопасность

- Не коммитьте `.env`, `terraform.tfvars`, state-файлы, OpenRC, приватные ключи и `inventory.ini`.
- Реальные IP-адреса, идентификаторы проектов и ВМ хранятся только в локальных файлах, исключённых из Git.
- `terraform plan` и логи могут содержать адреса и идентификаторы. Не публикуйте их.
- Существующая ВМ имеет `prevent_destroy = true`. После import нельзя выполнять `apply`, если plan предлагает замену или нежелательное изменение ВМ.
- CI включает Terraform validate, Ansible syntax check и Gitleaks.

## OpenStack CLI

1. Включите 2FA и доступ по API в VK Cloud.
2. Скачайте OpenRC v3 из настроек проекта.
3. Сохраните файл вне репозитория, например `~/.config/vkcloud/openrc.sh`.
4. Установите CLI в изолированное окружение:

```bash
python -m venv infra/.venv
infra/.venv/Scripts/python.exe -m pip install python-openstackclient
```

Для Linux используйте `infra/.venv/bin/python`.

Проверка:

```bash
bash infra/cli/check.sh
```

Если файл находится в другом месте, задайте `VKCLOUD_OPENRC`. Скрипт загружает OpenRC и выполняет `openstack project list` и `openstack flavor list`.

## Terraform

Скопируйте пример:

```bash
cp infra/terraform/terraform.tfvars.example infra/terraform/terraform.tfvars
```

Заполните только локальный `terraform.tfvars`: имя ВМ, зону, flavor, имя существующей ключевой пары и сети. Не записывайте туда пароли или ключи.

Получить допустимые значения после настройки CLI:

```bash
openstack availability zone list
openstack flavor list
openstack keypair list
openstack network list
```

Инициализация и проверка:

```bash
make -C infra validate
```

Для уже созданной ВМ выполните import, передавая её идентификатор только через окружение:

```bash
cd infra/terraform
VKCLOUD_VM_ID="..." bash import-existing.sh
terraform plan
```

Import не меняет облако. Plan может выявить несоответствия в образе, сети, блок-устройстве или группах безопасности. Согласуйте конфигурацию с фактическим состоянием. Не применяйте изменения, если они пересоздают ВМ.

Для новой ВМ сначала требуется отдельный `apply` после проверки стоимости и плана. Не используйте эту конфигурацию для автоматического создания второй машины поверх существующей.

## Ansible

Создайте локальный inventory:

```bash
cp infra/ansible/inventory.example.ini infra/ansible/inventory.ini
```

Заполните адреса, пользователя и путь к приватному ключу только в `inventory.ini`. Проверка SSH-хостов включена.

Ansible запускается в одном Docker-образе с зафиксированной версией `ansible-core`. Образ создаётся автоматически при первом запуске. Приватные SSH-ключи не копируются в образ; при наличии `~/.ssh` каталог монтируется только для чтения.

```bash
bash infra/ansible/run.sh -i inventory.ini playbooks/base.yml --syntax-check
bash infra/ansible/run.sh -i inventory.ini playbooks/benchmark.yml --syntax-check
```

Запуск выполняется из корня репозитория. Для проверки можно заменить `inventory.ini` на `inventory.example.ini`.

После успешного SSH-подключения:

- `playbooks/base.yml` устанавливает Docker и создаёт `/opt/itmo-vkr`;
- `playbooks/benchmark.yml` клонирует репозиторий и выполняет `make build`.

Версию исходников можно передать через `-e repo_version=<branch-or-tag>`. Секреты приложения не копируются playbook. Их нужно создавать на ВМ отдельно с правами `0600`.
