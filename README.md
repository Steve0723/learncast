# LearnCast

把本地或网盘里的视频，变成一个能在线观看的课程站。

上传视频 → 自动转码 → 浏览器播放，支持进度记忆、倍速、断点续播、观看历史。视频存在自己服务器上，不依赖任何第三方服务。

Go + SQLite 单二进制，不需要数据库服务、不需要对象存储、不依赖 Node 环境。也可以 Docker 一条命令部署。

## 快速开始

### 方式一：Docker 一键部署（推荐）

一条命令搞定下载和启动：

```bash
curl -fsSL https://raw.githubusercontent.com/Steve0723/learncast/main/install.sh | bash
```

脚本会自动下载项目、构建镜像、启动服务。首次运行需要几分钟（编译 Go 代码 + 拉取 ffmpeg），之后启动是秒级的。

不想用脚本的话，手动三步也一样：

```bash
git clone https://github.com/Steve0723/learncast.git
cd learncast
docker compose up -d
```

打开 http://localhost:5245 即可。

**Docker 常用命令**

```bash
docker compose logs -f        # 看日志
docker compose down           # 停止
docker compose up -d --build  # 更新代码后重新构建
```

所有数据（数据库、视频、封面）默认存在宿主机的 `/mnt/data/learncast/data`，删容器不会丢，备份就拷贝这个目录。

想换位置有两种方式：

```bash
# 方式一：部署时指定
DATA_DIR=/srv/learncast bash install.sh
```

```yaml
# 方式二：直接改 docker-compose.yml 里的 volumes
volumes:
  - /mnt/data/learncast/data:/app/data
```

冒号右边 `/app/data` 是容器内的路径，**不要改**。只改左边。

**改端口**：编辑 `docker-compose.yml` 里的 `ports`，冒号左边是宿主机端口，右边是容器内的，改左边就行：

```yaml
ports:
  - "5245:8080"   # 访问 http://localhost:5245
```

### 方式二：直接跑二进制（不用 Docker）

适合内存紧张、或者已经有 systemd 统一管理服务的机器。二进制是静态编译的，不依赖任何运行时。

**1. 准备依赖**

```bash
# Debian / Ubuntu
sudo apt update && sudo apt install -y ffmpeg git

# CentOS / RHEL / Rocky
sudo dnf install -y ffmpeg git
```

**2. 拉代码并编译**

```bash
sudo mkdir -p /opt/learncast && sudo chown $USER /opt/learncast
git clone https://github.com/Steve0723/learncast.git /opt/learncast
cd /opt/learncast
go build -trimpath -ldflags="-s -w" -o learncast .
```

没有 Go 环境的话，可以在别的机器上交叉编译好再传上去：

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o learncast .
scp learncast user@your-server:/opt/learncast/
```

**3. 先手动跑一次，确认能起来**

```bash
./learncast -addr :5245 -data ./data
```

看到「LearnCast 已启动」和 FFmpeg 路径就说明正常，Ctrl+C 停掉。

**4. 交给 systemd 常驻**

```bash
sudo useradd -r -s /usr/sbin/nologin learncast
sudo chown -R learncast:learncast /opt/learncast

sudo cp deploy/learncast.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now learncast
sudo systemctl status learncast
```

改端口或数据目录，编辑 `/etc/systemd/system/learncast.service` 里的 `ExecStart`，然后 `sudo systemctl restart learncast`。

日志：`journalctl -u learncast -f`

**关于转码占满 CPU**：视频转码会吃满所有核心。如果这台机器还跑着别的服务，把 service 文件里 `CPUQuota=200%` 的注释去掉，限制成 2 核。

### 首次登录

```
账号：admin@local
密码：admin123
```

**登录后请立刻到「账号管理」里新建一个自己的账号并改掉默认密码。**

## 使用流程

1. 顶部导航进「后台管理」
2. 新建课程（例如「Go 语言入门」）
3. 点进课程，把本地视频文件**直接拖进虚线框**，支持多选
4. 上传完成后自动排队转码，状态从「排队中」→「转码中」→「可播放」
5. 回首页点课程封面即可观看

转码时长为视频长度的一半左右（取决于 CPU）。一个 30 分钟的视频大约 10–15 分钟转完，期间可以正常使用其他功能。

### 任务管理

课程页的任务列表支持批量操作。勾选左侧方框（或点「全选」），然后：

| 操作 | 说明 |
|---|---|
| **暂停** | 中断下载，已下载的部分保留在 `.part` 里；已下载完的回到转码队列等待 |
| **恢复** | 从断点接着下，不会从头开始 |
| **重试** | 失败的重新排队；已有源文件的重新转码 |
| **删除** | 删任务连同视频文件，不可恢复 |

暂停对**正在下载**和**排队中**的任务都有效。单个任务也可以直接在行尾点「暂停」或「恢复」。

批量操作时页面会暂停自动刷新，避免勾选状态被刷掉。

## 从网盘导入视频

视频存在网盘里的话，不用先手动下载到本机再上传。后台课程页有「从网盘 / 直链导入」，粘贴地址即可，服务器会自己拉取、转码、入库。

**为什么不做网盘直连？** 百度网盘开放平台需要企业资质，夸克和 115 没有公开 API，阿里云盘接口不稳定。硬编码某家的逆向接口，可能两周就失效。所以这里只认标准的 HTTP 下载地址——用 [alist](https://github.com/AlistGo/alist)（或 OpenList）把网盘挂载起来，就能拿到直链，对任何网盘都成立。

### 用 alist 挂载网盘

```bash
docker run -d --restart=always -p 5244:5244 \
  -v /your/data:/opt/alist/data \
  xhofe/alist:latest
```

Windows 也可以下载 alist 的二进制直接运行。

打开 `http://localhost:5244`，进「管理 → 存储 → 添加」，选择你的网盘类型（夸克 / 115 / 百度 / 阿里云盘都支持），按提示填 Cookie 或授权。挂载成功后浏览文件，右键「复制链接」拿到直链，形如：

```
http://localhost:5244/d/课程/第01讲.mp4?sign=xxxxx
```

### 导入

回到本站后台课程页，展开「从网盘 / 直链导入」，把地址粘进去，一行一个：

```
https://alist.example.com/d/课程/第01讲.mp4?sign=xxx
第02讲 变量与类型|https://alist.example.com/d/课程/第02讲.mkv?sign=xxx
```

第二种写法可以自定义小节名称，不写就从地址里推断。

导入后状态依次是「待下载 → 下载中 → 排队中 → 转码中 → 可播放」，进度条实时更新。

### 关于限速

**只影响导入，不影响观看。** 视频是完整拉到本地磁盘后才转码的，观看时服务器读的是本地文件，跟网盘没有任何关系。导入完成后网盘会员到期、文件被删、限速到 10KB/s，都不影响播放。

实际限速参考：百度网盘非会员约 100KB/s（1GB 要下 3 小时），夸克几百 KB/s 到 1MB/s，115 相对宽松。嫌慢就晚上挂着下，或者临时开个会员集中导入——一次性成本，下完就永久在本地了。

下载支持断点续传：中途断了、关机了，重启后会从断点继续，不会从头再来。

## 在站内浏览网盘

后台 → 网盘，可以像文件管理器一样浏览网盘、勾选视频、整目录导入。支持三种来源：

| 来源 | 配置方式 | 适合 |
|---|---|---|
| **OpenList**（推荐） | 地址 + 管理员账号 | 已经部署了 OpenList，或要挂多个网盘 |
| 夸克网盘 | Cookie | 只有夸克，不想额外部署 |
| 115 网盘 | Cookie | 只有 115 |

### OpenList（推荐）

填 OpenList 的网页地址（如 `http://127.0.0.1:5244`）和管理员账号密码，保存前会真实登录验证一次。

配置好之后，**所有已挂载的网盘都能在这里浏览**，而且支持整目录递归导入——这是它比 Cookie 方式最大的优势。

### 夸克 / 115（Cookie 方式）

1. 浏览器登录 `pan.quark.cn`（或 `115.com`）
2. 按 F12 打开开发者工具，切到 **Network** 标签，刷新页面
3. 点任意一个请求，在 **Request Headers** 里找到 `Cookie`，复制整行值
4. 回本站「网盘」页，粘贴进输入框，点「验证并保存」

保存前会先发一次真实请求验证，Cookie 不对会直接提示，不会存进去一个坏配置。

### 导入方式

进入目录后可以这样导入：

- **勾选几个文件** → 「加入下载队列」
- **勾选文件夹** → 同样点「加入下载队列」，会把该文件夹连同所有子目录里的视频一起导入；勾选几个文件夹就一起导入
- **整个当前目录** → 「导入本目录全部」，不用逐个勾选，直接递归遍历当前目录（单次上限 300 个，最多 6 层深）

之后就是「待下载 → 下载中 → 转码中 → 可播放」，和直链导入完全一样。

### 必须知道的限制

**Cookie 方式不是官方接口。** 夸克网盘没有公开 API，115 的开放平台需要先申请应用。这里的实现是模拟网页端请求，所以：

- 网盘改版后接口可能失效，需要更新代码
- Cookie 有效期通常几周到几个月，过期后重新粘贴
- Cookie 等同于账号密码，以明文存在本机 SQLite 里，别把这台机器借给别人
- 115 非会员账号可能拿不到下载直链
- 频繁大量拉取可能触发网盘风控

**OpenList 方式没有这些问题**，因为接口适配由 OpenList 社区维护，网盘改版了你升级 OpenList 就行。

### 两种方式怎么选

| | 站内浏览 | alist |
|---|---|---|
| 部署成本 | 零 | 要跑一个服务 |
| 接口稳定性 | 依赖本项目代码 | 社区维护 |
| 支持网盘 | 夸克、115 | 几乎全部 |
| 适合 | 偶尔导入几个文件 | 长期、多网盘、大量导入 |

## 下载到本地

播放页控制条有「下载」按钮，右侧课程目录每节悬停时也会出现下载图标。下载的文件名是「课程名 - 小节名.mp4」，一次存多节也不会乱。

下载走的是同一个文件接口，支持断点续传，用 IDM、迅雷这类工具接管会更快。

## 观看历史

顶部导航「观看历史」，按最后观看时间倒序列出所有看过的视频。

每行显示：视频截图、小节名、所属课程、看到第几分钟、进度条、最后观看时间。看过的会标「已看完」。

- 播放时每 5 秒自动记录一次，关闭页面时用 `sendBeacon` 兜底保存，不会丢进度
- 鼠标移到某一行可以单独移除
- 右上角「清空记录」会删除全部记录，**各小节的播放进度也会一起重置**，下次打开会从头播

记录按账号隔离，每个用户只看得到自己的。数据存在 `progress` 表。

## 让同事也能访问

服务默认监听所有网卡。同一局域网内的设备用服务器的内网 IP 访问即可：

```bash
ip -4 addr show | grep inet     # 找到内网地址，例如 192.168.1.20
```

然后访问 `http://192.168.1.20:5245`。

如果打不开，是防火墙拦了：

```bash
# ufw（Debian / Ubuntu）
sudo ufw allow 5245/tcp

# firewalld（CentOS / RHEL）
sudo firewall-cmd --add-port=5245/tcp --permanent && sudo firewall-cmd --reload
```

**要给公网访问**，别直接把 5245 暴露出去。用 Nginx 反代 + HTTPS：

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

        # 视频流是长连接，别让代理提前断开
        proxy_buffering off;
        proxy_read_timeout 3600s;
    }
}
```

证书用 certbot 一条命令搞定：`sudo certbot --nginx -d video.example.com`

## 命令参数

```bash
./learncast -addr :5245          # 监听地址，改成 127.0.0.1:5245 则只允许本机访问
./learncast -data /var/lib/learncast   # 数据目录（数据库和视频存放位置）
```

Docker 部署时这两个参数已经写在 `docker-compose.yml` 和 `Dockerfile` 的 `CMD` 里了，一般不用改。

## 目录结构

```
learncast/
├── Dockerfile            多阶段构建：Go 编译 + ffmpeg 运行环境
├── docker-compose.yml    一条命令启动
├── install.sh            一键下载并部署脚本
├── deploy/
│   └── learncast.service   systemd 服务配置（不用 Docker 时用）
├── web/
│   ├── templates/        页面模板（改完需重新编译）
│   └── static/           CSS / JS
└── internal/
    ├── store/            数据层（SQLite）
    ├── server/           HTTP 接口与页面
    ├── transcode/        FFmpeg 转码队列
    ├── fetch/            从网盘/直链下载
    ├── pan/              网盘适配（OpenList / 夸克 / 115）
    └── media/            ffprobe 封装
```

运行时数据不在代码目录里，默认落在宿主机的 `/mnt/data/learncast/data`：

```
/mnt/data/learncast/data/
├── app.db                SQLite 数据库
├── videos/               转码后的 MP4
└── posters/              自动生成的封面截图
```

## 修改后重新编译

```bash
go build -trimpath -ldflags="-s -w" -o learncast .
```

页面模板和静态资源是**编译时打进二进制**的，改了 `web/` 下的文件必须重新 build 才生效。

## 常见问题

**上传后一直停在「排队中」**
找不到 FFmpeg。装一下：`sudo apt install ffmpeg`（Debian/Ubuntu）或 `sudo dnf install ffmpeg`（RHEL 系），确认 `ffmpeg -version` 能正常输出。

**转码失败**
在后台该行下方会显示具体错误。常见原因是源文件损坏，或者视频编码过于冷门。可以先本地用播放器确认文件能正常播放。

**从网盘导入报 403 / invalid signature**

这是网盘 CDN 的防盗链校验，不是站点的问题。先看日志里的「实际请求」那一行：

```
[下载] 实际请求 https://openlist.example.com/d/115/教程/xxx.mp4
```

- 域名是你的 **OpenList** → 走代理模式，403 来自 OpenList 本身或它前面的反向代理
- 域名是**网盘 CDN**（如 `cdnfhnfile.115cdn.net`）→ 302 直连模式

如果是后者，且响应体提示 `invalid signature`，说明 OpenList 的「网页代理」没开。

**原因**：115 这类网盘的 CDN 除了直链，还要求用地址里的 path 片段换取一个该 CDN 域名下的专属 Cookie，签名才算有效。这一步只有 OpenList 内部能完成，客户端算不出来，补什么 header 都没用。

**解决**：OpenList 管理后台 → 存储 → 编辑 → 打开**「网页代理」**。开启后 OpenList 自己转发文件流，不再 302 跳转。

注意别和 **「WebDAV 策略」**搞混，那是两个独立设置：

| 设置 | 控制什么 |
|---|---|
| 网页代理 | HTTP 直链 `/d/` 是否由 OpenList 转发 |
| WebDAV 策略 | WebDAV 协议（`/dav`）的行为，与 `/d/` 无关 |

**从网盘导入报 storage not found**

OpenList 找不到对应的挂载点。检查「OpenList 地址」是否只填了根地址（如 `https://openlist.example.com`），不要带挂载路径（如 `/115`）。填了之后从根目录开始浏览，点进挂载目录即可。

**播放时拖动进度条卡住**
本项目用 `http.ServeContent` 处理视频流，原生支持 HTTP Range（206 Partial Content），并强制 `-movflags +faststart` 把索引放到文件头部。这两点都保证拖动秒响应。如果你在前面套了 Nginx，注意别对视频开启 gzip。

**端口被占用**
换一个：`./learncast -addr :9000`，或改 `docker-compose.yml` 的 ports

## 技术说明

- **转码策略**：分三档。源文件已是 H.264+AAC 且索引在文件头部 → 直接接管，不复制不转码；编码兼容但索引在末尾 → 重封装（`-c copy`），几秒钟；其他格式 → 真正重编码（CRF 23，最长边限制 1920）。
- **上传**：原始文件流直接写盘，不经过 multipart 解析、不读进内存，20GB 以内的文件都能稳定处理。
- **进度记忆**：播放时每 5 秒同步一次，关闭页面时用 `sendBeacon` 兜底，下次进来自动续播。
- **密码**：PBKDF2-HMAC-SHA256，12 万次迭代，每个账号独立盐值。
