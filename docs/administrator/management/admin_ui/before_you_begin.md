---
sidebar_position: 1
sidebar_label: Before You Begin
title: Before You Begin
sidebar_custom_props: {
  categoryIcon: LucideInfo
}
---

# Before You Begin

## Access the Admin UI

System administrators can access the RAGFlow Admin UI in a browser. In Docker Compose deployments, the Admin UI is separated from public application traffic (`80`/`443`, which return `403` for `/admin` and `/api/v1/admin`) and served on the loopback-bound administrative listener (`http://127.0.0.1:8081/admin` by default, configurable via `ADMIN_BIND_ADDR` and `ADMIN_WEB_HTTP_PORT`). Use SSH port forwarding or bind `ADMIN_BIND_ADDR` to a trusted management network rather than exposing the Admin UI on public interfaces.

After entering the Admin UI, administrators can check service status, manage user accounts, and configure the code execution sandbox. The Admin UI should be exposed only to trusted administrators.

![Enter The Admin Console](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/enter_the_admin_console.jpg)

Regular users do not need to enter the Admin UI when they use business features such as Datasets, chat, Agent, files, and model providers.

## Initial Administrator Account

When the OSS server starts, it initializes the Admin service automatically. If no superuser exists,
it creates the administrator account `admin@ragflow.io`. The initial password
comes from `DEFAULT_SUPERUSER_PASSWORD` or `ADMIN_DEFAULT_PASSWORD`; if neither
is set, RAGFlow generates a random password and writes it to
`logs/admin_bootstrap_password.txt`.

The checked-in Docker configuration leaves `ADMIN_DEFAULT_PASSWORD` unset so
first startup generates a unique random password in
`docker/ragflow-logs/admin_bootstrap_password.txt` (mode `0600`). You can
alternatively set a deployment-specific `ADMIN_DEFAULT_PASSWORD` (or
`DEFAULT_SUPERUSER_PASSWORD`) before first startup. This setting only
initializes the first superuser—existing credentials are preserved on restarts
and upgrades.

This account is used to initialize the system and create subsequent administrator accounts. It is not recommended as a long-term shared daily operations account.

After signing in with the initial bootstrap password, rotate it (and remove
`admin_bootstrap_password.txt`) and create separate accounts for different
administrators. In daily administration, grant the `Superuser` identity only to
users who actually need Admin UI responsibilities.
