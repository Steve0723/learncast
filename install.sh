#!/usr/bin/env bash
# 一键下载并部署 LearnCast
#
#   curl -fsSL https://raw.githubusercontent.com/Steve0723/learncast/main/install.sh | bash
#
# 自定义安装目录：INSTALL_DIR=/opt/learncast bash install.sh
# 自定义数据目录：DATA_DIR=/mnt/data/learncast/data bash install.sh

set -euo pipefail

REPO="Steve0723/learncast"
BRANCH="main"
DIR="${INSTALL_DIR:-learncast}"
PORT="${PORT:-5245}"
DATA_DIR="${DATA_DIR:-/mnt/data/learncast/data}"

info() { printf '\033[36m%s\033[0m\n' "$*"; }
warn() { printf '\033[33m%s\033[0m\n' "$*"; }
die()  { printf '\033[31m%s\033[0m\n' "$*" >&2; exit 1; }

command -v docker >/dev/null 2>&1 || die "没找到 docker，请先安装：https://docs.docker.com/get-docker/"
docker compose version >/dev/null 2>&1 || die "没找到 docker compose 插件，请升级 Docker Desktop 或安装 compose 插件"

if [ -d "$DIR" ] && [ -f "$DIR/docker-compose.yml" ]; then
  info "目录 $DIR 已存在，直接使用"
  cd "$DIR"
else
  info "下载项目到 ./$DIR …"
  mkdir -p "$DIR"
  curl -fsSL "https://github.com/$REPO/archive/refs/heads/$BRANCH.tar.gz" \
    | tar -xz --strip-components=1 -C "$DIR" \
    || die "下载失败，检查仓库地址是否正确、网络是否可达 GitHub"
  cd "$DIR"
fi

# 数据目录放在宿主机上，容器重建不会丢
mkdir -p "$DATA_DIR" || die "无法创建数据目录 $DATA_DIR，检查权限或改用 DATA_DIR=/别的路径"
info "数据目录 $DATA_DIR"

# 允许用 PORT 环境变量覆盖对外端口，比如 PORT=9000 bash install.sh
if [ "$PORT" != "5245" ]; then
  if sed -i "s|\"5245:8080\"|\"$PORT:8080\"|" docker-compose.yml 2>/dev/null; then
    info "对外端口已改为 $PORT"
  else
    warn "自动改端口失败，请手动编辑 docker-compose.yml 的 ports"
  fi
fi

info "构建镜像并启动（首次会编译 Go 代码、拉取 ffmpeg，需要几分钟）…"
DATA_DIR="$DATA_DIR" docker compose up -d --build

info "部署完成"
echo
echo "  访问地址   http://localhost:$PORT"
echo "  初始账号   admin@local / admin123   （登录后请立刻改密码）"
echo "  数据目录   $DATA_DIR"
echo
echo "  查看日志   docker compose logs -f"
echo "  停止服务   docker compose down"
echo "  更新版本   docker compose up -d --build"
