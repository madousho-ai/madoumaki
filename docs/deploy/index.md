---
description: 用仓库里的 Docker Compose 配置部署 Madoumaki：必填的环境变量、PostgreSQL、反向代理、数据卷、升级和加密密钥。
---

# 用 Docker Compose 部署

Madoumaki 是一个 Go 二进制，管理面板打包在里面。运行时另外需要一个 Valkey；数据库用 SQLite（默认）或 PostgreSQL。仓库里的 `deploy/compose.yaml` 把这些都配好了。

## 从源码构建并启动

```bash
git clone https://github.com/madousho-ai/madoumaki.git
cd madoumaki/deploy
cp .env.example .env
# 编辑 .env
docker compose up -d --build
```

镜像在本机从源码构建。容器里的服务听 8080 端口，宿主机上发布的端口默认也是 8080，可以用 `MADOUMAKI_HTTP_PORT` 改。

## 用预构建的镜像

每个正式版本都会在 GitHub 容器仓库发布 `linux/amd64` 和 `linux/arm64` 两种架构的镜像：`ghcr.io/madousho-ai/madoumaki`。版本 `vX.Y.Z` 对应的镜像标签是 `X.Y.Z`，此外 `X.Y` 指向这个小版本最新的补丁版，`latest` 指向最新的正式版。

`compose.yaml` 也要用同一个版本的，所以要检出对应的 tag，再在 `.env` 里指定镜像（下面以 `v0.1.0` 为例）：

```bash
git clone --branch v0.1.0 https://github.com/madousho-ai/madoumaki.git
cd madoumaki/deploy
cp .env.example .env
# 编辑 .env，并加上一行：MADOUMAKI_IMAGE=ghcr.io/madousho-ai/madoumaki:0.1.0
docker compose pull
docker compose up -d
```

不加 `--build`，Compose 就直接用拉下来的镜像，不会在本机构建。

`deploy/.env` 里必填的几项：

| 环境变量 | 说明 |
|---|---|
| `MADOUMAKI_APP_PUBLIC_URL` | 管理面板对外的地址，登录链接和执行记录的链接都用它 |
| `MADOUMAKI_TELEGRAM_TOKEN` | 主 Bot 的 token |
| `MADOUMAKI_AUTH_ROOT_IDS` | Root 的 Telegram 用户 ID，至少一个 |
| `MADOUMAKI_VALKEY_URL` | Compose 里保持 `redis://valkey:6379/0` |
| `MADOUMAKI_SECRETS_KEY` | 加密密钥，`openssl rand -base64 32` 生成 |

完整的配置项见[配置项](./config)。

::: warning 加密密钥不能更换
LLM上游的密钥和用户 Bot 的 token 用 `MADOUMAKI_SECRETS_KEY` 加密存储。这个密钥不支持更换；丢了只能运行 `madoumaki secrets reset --yes` 清空所有已保存的密钥，再逐个重填。
:::

## 使用 PostgreSQL

`compose.yaml` 里带了一个 `pg` profile。在 `.env` 里设好：

```bash
POSTGRES_PASSWORD=<密码>
MADOUMAKI_DATABASE_DRIVER=postgres
MADOUMAKI_DATABASE_DSN=postgres://madoumaki:<密码>@postgres:5432/madoumaki?sslmode=disable
```

然后用 `docker compose --profile pg up -d --build` 启动。

## 反向代理

管理面板通常放在 HTTPS 反向代理后面。把代理的地址填进 `MADOUMAKI_NET_TRUSTED_PROXIES`（CIDR 或 IP，多个用逗号分隔），Madoumaki 才会信任代理带来的客户端地址。

## 数据存在哪

| 数据卷 | 内容 |
|---|---|
| `data` | SQLite 数据库等 |
| `images` | 执行记录存下的图片 |
| `valkey` | Valkey 的数据 |
| `postgres` | 用 PostgreSQL 时的数据库 |

备份时至少要备份数据库（`data` 卷或 PostgreSQL）和 `.env` 里的 `MADOUMAKI_SECRETS_KEY`。

## 升级

```bash
git pull
docker compose up -d --build
```

用预构建的镜像时，先检出新版本的 tag（`git fetch --tags && git checkout vX.Y.Z`），把 `.env` 里的 `MADOUMAKI_IMAGE` 改成新版本，再执行 `docker compose pull && docker compose up -d`。

## 健康检查

镜像自带 `madoumaki healthcheck`，Compose 用它探测 `/healthz`。容器的健康状态可以用 `docker compose ps` 看。
