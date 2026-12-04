# LearnCast

把本地或网盘里的视频，变成一个能在线观看的课程站。

上传视频 → 自动转码 → 浏览器播放，带进度记忆、倍速、断点续播、观看历史。视频存在自己的服务器上，不依赖任何第三方服务。

Go + SQLite 单二进制：不需要数据库服务、不需要对象存储、不依赖 Node。

## 快速开始

### Docker（推荐）

```bash
curl -fsSL https://raw.githubusercontent.com/Steve0723/learncast/main/install.sh | bash
```

首次运行要编译镜像并拉取 ffmpeg，几分钟；之后启动是秒级。不想用脚本就手动：

```bash
git clone https://github.com/Steve0723/learncast.git
cd learncast && docker compose up -d
```

打开 http://localhost:5245 。

```bash
docker compose logs -f        # 日志
docker compose down           # 停止
docker compose up -d --build  # 更新代码后重建
```

数据默认落在宿主机 `/mnt/data/learncast/data`（数据库 + 视频 + 封面），删容器不丢。换位置用 `DATA_DIR=/srv/learncast bash install.sh`，换端口用 `PORT=8080 bash install.sh`（两个可以一起给）；也可以直接改 `docker-compose.yml` —— `volumes` 和 `ports` 都改冒号左边，右边 `/app/data`、`8080` 别动。

### 二进制 + systemd

适合内存紧张、或已经用 systemd 统一管服务的机器。

```bash
sudo apt update && sudo apt install -y ffmpeg git   # Debian/Ubuntu
sudo dnf install -y ffmpeg git                      # RHEL/CentOS/Rocky

sudo mkdir -p /opt/learncast && sudo chown $USER /opt/learncast
git clone https://github.com/Steve0723/learncast.git /opt/learncast
cd /opt/learncast && go build -trimpath -ldflags="-s -w" -o learncast .

./learncast -addr :5245 -data ./data   # 先手动跑一次，看到「LearnCast 已启动」即正常
```

这里统一用 5245，跟 Docker 保持一致；不传 `-addr` 就是默认的 `:8080`。

没有 Go 环境就交叉编译后传上去：

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o learncast .
scp learncast user@your-server:/opt/learncast/
```

交给 systemd 常驻：

```bash
sudo useradd -r -s /usr/sbin/nologin learncast
sudo chown -R learncast:learncast /opt/learncast
sudo cp deploy/learncast.service /etc/systemd/system/
sudo systemctl daemon-reload && sudo systemctl enable --now learncast
journalctl -u learncast -f
```

改端口或数据目录，改 service 里的 `ExecStart` 后 `sudo systemctl restart learncast`。转码会吃满所有核心，机器上还有别的服务就把 service 里 `CPUQuota=200%` 的注释去掉，限制成 2 核。

### 首次登录

账号 `admin@local`，密码 `admin123`。

**登录后请立刻到「账号管理」新建自己的账号并改掉默认密码。**

## 使用

### 建课程、传视频

1. 顶部导航进「后台管理」，新建课程
2. 点进课程，点某个阶段的「上传视频」选文件，或**直接把文件拖到那张卡片上**（支持多选）
3. 状态依次是「排队中 → 转码中 → 可播放」

支持的格式：`mp4 / m4v / mkv / mov / avi / webm / flv / wmv / ts / mpg / mpeg / m2ts`，单个文件上限 20GB。已经是 H.264+AAC 的 MP4 会被直接接管，不做转码。

30 分钟的视频大约转 10–15 分钟（取决于 CPU），期间可以正常用其它功能。

### 按阶段组织课程

课程下面可以再分阶段，比如「第一阶段 · 入门」「第二阶段 · 并发」。课程页顶部填个名字点「添加阶段」就有了。

- 每个阶段是一张卡片，卡片自带「上传视频 / 网盘导入 / 直链导入」，**从哪里点进去的视频就归属哪个阶段**，不用再手动归类
- 「阶段设置」里可以改名、上移下移调整顺序、删除阶段
- 删除阶段不会删视频，里面的小节退回「未分阶段」
- 小节行下面的下拉框可以把单条挪到别的阶段
- 观看页右侧目录按阶段折叠，并显示每个阶段的完成进度

老课程升级后原有小节归到「未分阶段」，不会丢。

### 批量任务管理

勾选左侧方框（或点「全选」）后：

| 操作 | 说明 |
|---|---|
| **暂停** | 中断下载，已下载部分留在 `.part`；已下完的回到转码队列等待 |
| **恢复** | 从断点续传，不从头开始 |
| **重试** | 失败的重新排队；已有源文件的重新转码 |
| **删除** | 删任务连同视频文件，不可恢复 |

单条也可以在行尾点「暂停 / 恢复」。批量操作时页面会暂停自动刷新，避免勾选状态被刷掉。

### 观看与下载

- 播放页控制条有「下载」按钮，右侧目录每节悬停也有下载图标；文件名是「课程名 - 小节名.mp4」，存多节不会乱
- 下载走同一个文件接口，支持 Range 断点续传，可以用 IDM / 迅雷接管
- 「观看历史」按最后观看时间倒序，显示截图、小节、课程、进度和最后时间，看过的标「已看完」
- 进度每 5 秒记录一次，关页面用 `sendBeacon` 兜底；记录按账号隔离
- 右上角「清空记录」会连各小节播放进度一起重置

## 导入网盘视频

两条路：**直链导入**（任何网盘都能用）和**站内浏览网盘**（在站内像文件管理器一样挑）。

### 直链导入（alist / OpenList）

**为什么不做网盘直连**：百度网盘开放平台要企业资质，夸克和 115 没有公开 API，阿里云盘接口不稳定，硬编码某家逆向接口可能两周就失效。所以这里只认标准 HTTP 地址——用 [alist](https://github.com/AlistGo/alist)（或 OpenList）把网盘挂载起来拿直链，对任何网盘都成立。

```bash
docker run -d --restart=always -p 5244:5244 \
  -v /your/data:/opt/alist/data \
  xhofe/alist:latest
```

打开 `http://localhost:5244` → 管理 → 存储 → 添加，选网盘类型填 Cookie 或授权。挂载好后浏览文件、右键「复制链接」，形如：

```
http://localhost:5244/d/课程/第01讲.mp4?sign=xxxxx
```

回到课程页某个阶段的「直链导入」，一行一个地址：

```
https://alist.example.com/d/课程/第01讲.mp4?sign=xxx
第02讲 变量与类型|https://alist.example.com/d/课程/第02讲.mkv?sign=xxx
```

第二种写法可自定义小节名，不写就从地址推断。

**限速只影响导入，不影响观看**：视频完整拉到本地磁盘后才转码，播放读的是本地文件。导入完成后网盘会员到期、文件被删、限速到 10KB/s，都不影响播放。参考速度：百度非会员约 100KB/s（1GB 要 3 小时），夸克几百 KB/s 到 1MB/s，115 相对宽松。中途断了重启会续传。

### 站内浏览网盘

后台 → 网盘，像文件管理器一样浏览、勾选、整目录导入。支持三种来源：

| 来源 | 配置 | 优势 |
|---|---|---|
| **OpenList**（推荐） | 地址 + 管理员账号 | 能浏览所有已挂载网盘，支持整目录递归 |
| 夸克网盘 | Cookie | 不用额外部署 |
| 115 网盘 | Cookie | 不用额外部署 |

**OpenList**：填网页地址（如 `http://127.0.0.1:5244`）和管理员账号密码，保存前会真实登录验证一次。

**夸克 / 115**：浏览器登录 → F12 → Network → 刷新页面 → 点任意请求 → 复制 Request Headers 里的整行 `Cookie` → 回本站粘贴保存。保存前会发一次真实请求验证，Cookie 不对不会存进去。

**导入方式**：右上角先选好「目标课程 / 阶段」（课程下有阶段时会一并列出），然后

- 勾文件 → 「加入下载队列」
- 勾文件夹 → 同样「加入下载队列」，会把该文件夹连同所有子目录里的视频一起导入
- 整个当前目录 → 「导入本目录全部」，不用逐个勾选（单次上限 300 个，最多 6 层深）

之后和直链导入一样：待下载 → 下载中 → 转码中 → 可播放。

**Cookie 方式的限制**（模拟网页端请求，不是官方接口）：

- 网盘改版后接口可能失效，需要更新代码
- Cookie 通常几周到几个月过期，过期重新粘贴
- Cookie 等同账号密码，明文存在本机 SQLite，别把机器借给别人
- 115 非会员可能拿不到直链；频繁大量拉取可能触发风控

**怎么选**：只是偶尔导几个文件，用 Cookie 方式（零部署）；长期、多网盘、大量导入，用 OpenList / alist（接口由社区维护，网盘改版升级 OpenList 就行）。

## 对外访问

服务默认监听所有网卡，局域网直接访问 `http://内网IP:5245`（`ip -4 addr show | grep inet` 找地址；没改端口的话就是默认的 8080）。打不开多半是防火墙：

```bash
sudo ufw allow 5245/tcp                                                          # Debian/Ubuntu
sudo firewall-cmd --add-port=5245/tcp --permanent && sudo firewall-cmd --reload  # RHEL 系
```

公网访问别直接暴露 5245，用 Nginx 反代 + HTTPS：

```nginx
server {
    listen 443 ssl http2;
    server_name video.example.com;
    ssl_certificate     /etc/letsencrypt/live/video.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/video.example.com/privkey.pem;

    client_max_body_size 0;   # 视频上传不限大小

    location / {
        proxy_pass http://127.0.0.1:5245;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_buffering off;          # 视频是长连接，别让代理提前断开
        proxy_read_timeout 3600s;
    }
}
```

证书用 certbot 一条命令：`sudo certbot --nginx -d video.example.com`。

## 运维

**命令参数**

```bash
./learncast                                   # 默认 :8080，数据放 ./data
./learncast -addr :5245                       # 监听地址；127.0.0.1:5245 则只允许本机访问
./learncast -data /var/lib/learncast          # 数据目录（数据库和视频）
```

Docker 部署时这两个参数已写在 `docker-compose.yml` / `Dockerfile` 的 `CMD` 里（容器内是 `:8080`，对外映射成 5245），一般不用改。

**数据目录**

```
<data>/
├── app.db       SQLite 数据库（WAL 模式，旁边会有 app.db-wal / app.db-shm）
├── videos/      转码后的 MP4
└── posters/     自动生成的封面截图
```

备份就把整个目录拷走。服务在跑时是 WAL 模式，光拷 `app.db` 会漏掉还在 `-wal` 里的改动——要么先停服务再拷，要么连 `app.db-wal`、`app.db-shm` 一起拷。

**代码结构**

```
learncast/
├── Dockerfile / docker-compose.yml / install.sh
├── deploy/learncast.service   systemd 服务配置
├── web/                       templates（编译期嵌入）、static（CSS/JS）
└── internal/
    ├── store/                 SQLite 数据层
    ├── server/                HTTP 接口与页面
    ├── transcode/             FFmpeg 转码队列
    ├── fetch/                 网盘 / 直链下载
    ├── pan/                   OpenList / 夸克 / 115 适配
    └── media/                 ffprobe 封装
```

页面模板和静态资源是编译期打进二进制的，改了 `web/` 必须重新编译：

```bash
go build -trimpath -ldflags="-s -w" -o learncast .
```

## 常见问题

**上传后一直停在「排队中」**
找不到 FFmpeg。`sudo apt install ffmpeg`（Debian/Ubuntu）或 `sudo dnf install ffmpeg`（RHEL 系），确认 `ffmpeg -version` 有输出。

**转码失败**
后台该行下方会显示具体错误，多半是源文件损坏或编码太冷门，先用本地播放器确认能播。

**端口被占用**
换一个：`./learncast -addr :9000`，或改 `docker-compose.yml` 的 ports。

**播放拖动进度条卡住**
服务端用 `http.ServeContent` 处理视频流，原生支持 Range（206），转码时强制 `-movflags +faststart` 把索引放文件头部。前面套了 Nginx 记得别对视频开 gzip。

**从网盘导入报 storage not found**
OpenList 找不到挂载点。检查「OpenList 地址」是否只填了根地址（如 `https://openlist.example.com`），不要带挂载路径（如 `/115`）；然后从根目录点进挂载目录。

**从网盘导入报 403 / invalid signature**
网盘 CDN 的防盗链校验，不是站点的问题。先看日志里的「实际请求」：

```
[下载] 实际请求 https://openlist.example.com/d/115/教程/xxx.mp4
```

- 域名是 **OpenList** → 403 来自 OpenList 本身或它前面的反向代理
- 域名是**网盘 CDN**（如 `cdnfhnfile.115cdn.net`）→ 302 直连，且响应体提示 `invalid signature`

后者说明 OpenList 的「网页代理」没开：115 这类 CDN 除了直链，还要求用地址里的 path 片段换取该 CDN 域名下的专属 Cookie，这一步只有 OpenList 内部能完成，客户端补什么 header 都没用。去 OpenList 管理后台 → 存储 → 编辑 → 打开**「网页代理」**，让它自己转发文件流。

别和**「WebDAV 策略」**搞混：网页代理控制 HTTP 直链 `/d/` 是否由 OpenList 转发，WebDAV 策略只影响 `/dav`。

## 技术说明

- **转码分三档**：源文件已是 H.264+AAC 且索引在头部 → 直接接管，不复制不转码；编码兼容但索引在末尾 → 重封装（`-c copy`），几秒；其余 → 真重编码（CRF 23，最长边限制 1920）
- **上传**：原始文件流直接写盘，不经 multipart、不读进内存，20GB 以内稳定
- **进度**：播放时每 5 秒同步一次，关页面用 `sendBeacon` 兜底，下次自动续播
- **密码**：PBKDF2-HMAC-SHA256，12 万次迭代，每个账号独立盐值
