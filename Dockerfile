# ---- 构建阶段 ----
FROM golang:1.27-alpine AS builder

WORKDIR /src

# 先只拷依赖清单，让这一层能被缓存复用
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# modernc.org/sqlite 是纯 Go 实现，不需要 CGO，编译出的是静态二进制
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/video-site .

# ---- 运行阶段 ----
FROM alpine:3.21

# ffmpeg 用于转码和生成封面；ca-certificates 用于从网盘拉取 https 视频
RUN apk add --no-cache ffmpeg ca-certificates tzdata

WORKDIR /app

COPY --from=builder /out/video-site .

# 页面模板和静态资源已经 embed 进二进制，运行镜像里不需要 web 目录
ENV TZ=Asia/Shanghai
EXPOSE 8080
VOLUME ["/app/data"]

ENTRYPOINT ["/app/video-site"]
CMD ["-addr", ":8080", "-data", "/app/data"]
