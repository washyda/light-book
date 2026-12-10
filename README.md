# LightBook · 轻阅

基于 [luanmuc/legado-book-sources](https://github.com/luanmuc/legado-book-sources) 的 Go 阅读服务。读者端和管理台都用 React + [HeroUI](https://heroui.com/) 构建，生产构建将前端和 PWA 资源嵌入 Go 二进制。

- **读者端**（/）需要登录。每个账号有独立的书架和阅读进度，支持 TXT / EPUB 导入和章节目录。移动端默认横向分页，可切换纵向连续滚动，向下滑过章尾即可接着读。轻点正文可打开目录、排版、换源和离线工具。触屏平板同样支持左右滑动及点按翻页，正文随屏幕铺开，右上角的阅读菜单可以展开操作栏。桌面使用常驻工具栏与居中正文，支持鼠标选字、滚轮和键盘操作。阅读器会在此设备记录文字位置，在换字号或阅读方式时尽量留在原段落。直接按书名或作者聚合搜索，无需先选书源。在线书可在原正文保持可读时准备新源，核验新章成功后才替换。
- **管理台**（/admin）只用管理员密码登录，不需要管理员用户名。支持书源搜索、分组筛选、编辑完整 Legado JSON、启停、同步和导入导出。「账号管理」可创建读者账号、重置密码或停用账号。**没有公开注册入口或注册 API。**
- **PWA** 在 localhost 或 HTTPS 下可安装。可从书架下载整本，也可在阅读器下载当前章或接下来最多 5 章。离线书库可查看占用、暂停、续下或移除副本，关掉 App 前已下载的章节会保留。断网时可打开已保存的章节，联网时同步离线进度。离线访问需要最近 24 小时内在该设备验证过账号，退出会删除该设备的离线副本。

## 启动

### Podman Compose

在项目目录准备 `.env`。只需设置 `LIGHTBOOK_ADMIN_PASSWORD`，读者账号不需要写进配置文件。用当前用户运行 Podman，不需要 `sudo`。

~~~sh
if [ ! -e .env ]; then
  (umask 077 && printf 'LIGHTBOOK_ADMIN_PASSWORD=%s\n' "$(openssl rand -hex 24)" > .env)
fi
mkdir -p data
podman compose -f podman-compose.yml up -d --build
~~~

在 Podman 主机上可访问 [读者端](http://127.0.0.1:28823) 或 [管理台](http://127.0.0.1:28823/admin#accounts)。容器使用宿主网络，但 Go 只监听 `127.0.0.1:28823`，不发布 LAN 端口。用 `.env` 中的密码登录管理台，然后在「账号管理」添加读者。镜像已经构建且代码没有更新时，可以省略 `--build`。`podman-compose -f podman-compose.yml` 也可替代 `podman compose -f podman-compose.yml`。

从旧版升级时，把 `.env` 的 `LIGHTBOOK_ADMIN_TOKEN` 改名为 `LIGHTBOOK_ADMIN_PASSWORD`，原值可以保留。重新构建不会改动读者账号或书架数据。

~~~sh
podman compose -f podman-compose.yml ps
podman compose -f podman-compose.yml logs -f lightbook
podman compose -f podman-compose.yml down
~~~

项目的 `./data/` 直接挂载到容器的 `/data/`。首次启动自动创建 `data/lightbook.db`，书源、账号、书架、正文和阅读进度都存在里面。重建镜像或执行 `down` 不会删除它，`data/` 不纳入版本控制。

要从空库重新测试，先 `down` 停止服务，再把 `data/` 移到项目外备份。重新创建 `data/` 并启动后，LightBook 会建一个新数据库。

### 通过 FRP 访问

FRP 负责对外 HTTPS，LightBook 不需要配置证书、公网域名或可信代理名单。让同一台主机上的 `frpc` 以 HTTP 转发到 `127.0.0.1:28823`。HTTPS 入口需保留原始 `Host`、覆盖 `X-Forwarded-Proto: https`，并转发真实客户端的 `X-Forwarded-For`（否则所有公网请求会回退共享本机回环的登录限流桶）。若使用 SakuraFrp 的自动 HTTPS，应使用 HTTP 反代模式而不是 TCP 直通。

### 直接运行

需要 Go 1.26+、Node.js 24 和 npm。

~~~sh
make build
export LIGHTBOOK_ADMIN_PASSWORD="$(openssl rand -hex 24)"
printf '管理员密码：%s\n' "$LIGHTBOOK_ADMIN_PASSWORD"
./bin/lightbook
~~~

1. 打开 [管理台](http://127.0.0.1:28823/admin#accounts)，输入当前 shell 生成的管理员密码。
2. 在「账号管理」添加读者账号。
3. 用该账号登录 [读者端](http://127.0.0.1:28823)，导入书籍或从在线书源搜索。首次启动会后台同步上游。

生产环境应把管理员密码保存到部署平台的环境变量或密钥配置。直接运行 Go 二进制时默认仅监听本机。手机或平板需通过可访问的 HTTPS 地址使用 PWA。

离线章节和待同步进度保存于当前设备浏览器的 IndexedDB，按账号隔离。静态 App 外壳由 Service Worker 缓存，登录和书架 API 响应不会进入静态缓存。手动下载的上限为每账号 128 MiB。阅读器另行保留最近读过的 8 本书，每本最多 24 章和 4 MiB 正文，再次打开时优先读取相同书源版本的本地正文。两类缓存都受浏览器可用空间限制。章节加载和下载遇到临时网络错误时最多自动重试 3 次。下载在 App 打开时运行，暂停或关闭后可从已保存的部分继续。

| 环境变量 | 默认值 | 用途 |
| --- | --- | --- |
| LIGHTBOOK_ADDR | 127.0.0.1:28823 | HTTP 监听地址，只接受回环 IP 和固定端口 |
| LIGHTBOOK_DB_FILE | data/lightbook.db | SQLite 数据库路径，容器内默认为 /data/lightbook.db |
| LIGHTBOOK_ADMIN_PASSWORD | 未配置 | 登录管理台所需的唯一密码，Compose 启动时必填 |
| LIGHTBOOK_BOOTSTRAP | true | 设 false 可跳过启动时的首次同步 |

备份时建议先停止服务，再复制 `data/` 或 `data/lightbook.db`。服务运行时使用 WAL，不要单独复制数据库主文件作为在线备份，需使用 SQLite 备份工具。每个数据库文件由一个 LightBook 实例管理，不要同时启动容器和本机进程访问同一个库。读者和管理员会话与书架、进度一并持久化，正常重启不影响未过期会话。从仅在内存中保存会话的版本升级时，用户需重新登录一次。

## 书源与阅读兼容性

- GitHub 同步使用上游 main 分支的 books.json，失败时保留原数据。以原始 bookSourceUrl 去重，本地修改、启停和删除不会被后续同步覆盖。
- 在线正文在显示前使用上游 [clean_rules.json](https://github.com/luanmuc/legado-book-sources/blob/main/clean_rules.json) 中「广告净化」组启用的 142 条通用非脚本正文规则。规则随应用发布，近期阅读与离线下载保留原文，再次打开时使用当前版本净化。
- 管理端可以保存和下载完整的 Legado JSON，下载后可导入 Legado。书源清单、详情和 JSON 导出只允许管理员读取，不再提供匿名订阅链接。如果此前上传过带密钥、Cookie 或私人令牌的书源且旧版曾在公网运行，应轮换这些凭据。
- 网页阅读只支持**部分静态 HTML 书源**，包含常见 CSS 选择器、Legado class/id/tag 规则、简单清理和最多三页的目录。暂不支持 JavaScript、WebView、Cookie/登录、POST、JSONPath、XPath 或分页正文。Go 并行查询已启用的兼容候选，合并同名同作者的结果。慢站或失败的站点不会抹掉其他来源的结果，实际内容仍取决于上游。
- 读者首页内置男频、女频推荐书单，点书通过现有书源聚合搜索，不保证每本书都有可用来源，已在书架的书可以直接打开。读者端统一使用由书名生成的通用封面。
- 阅读主题默认跟随系统深浅色，也可以在阅读设置中固定为明亮、纸张、柔绿或夜间。手机点中间显示或收起阅读工具，左右点按上一页／下一页。连续滚动时按屏前后移动。
- 小说正文与章节以纯文本渲染。导入支持 UTF-8 或 GB18030 的 TXT、无 DRM 的文字版 EPUB，不支持固定版式或插图。单个文件上限 16 MiB，服务器导入正文额度为每个读者 256 MiB、全站合计 2 GiB，不影响浏览器离线缓存的独立上限。

### 书源健康与复检

管理台可以按健康状态筛选书源，查看判定原因、上次检查和预计复检时间，也可以手动复检。健康记录保存在 SQLite，与管理员设置的启停独立，原始 Legado 导出不包含这些记录。修改抓取规则后，旧规则的健康结论不再适用。

- 第一次在服务启动约 90 秒后开始，之后每 24 小时最多启动一次。上次启动时间保存在 SQLite，重启不会补跑同一轮。任务以两个并发逐步检查当时已到期的启用源，优先复检疑似废弃源。停用源不参加定时检查，仍可手动复检。
- 能从搜索结果打开目录、读到章节正文才算验证可用。没搜到样书不等于站点下线，超时和限流按暂时异常处理，规则错误和暂不兼容也分别记录。
- 只有收集到至少三次明确下线证据（相邻至少间隔 8 小时，首末至少跨 48 小时）才标记疑似废弃，例如域名明确不存在，或同站首页和搜索入口均确认返回 HTTP 410。每日任务会优先处理到期的疑似源。如果搜索已能正常响应但未验证到可读正文，会撤销疑似标记，但不会直接标为可用。疑似废弃会降低聚合搜索优先级，但不会自动停用或删除，也不影响读者主动换源。

## HTTP API

### 公开接口

| 请求 | 结果 |
| --- | --- |
| GET /api/v1/health | 健康检查 |
| GET /api/v1/config | 是否已配置管理员密码 |

### 管理接口

先用密码登录，再通过服务端返回的 HttpOnly 会话 Cookie 调用管理接口。管理员会话和读者会话各自独立。发送 JSON 请求体时使用 application/json。

| 请求 | 请求体 |
| --- | --- |
| POST /api/v1/admin/login | {"password":"管理员密码"} |
| GET /api/v1/admin/session | 无，检查管理员会话 |
| POST /api/v1/admin/logout | 无，退出管理台 |
| GET /api/v1/admin/source-health | 无，查询健康状态统计及定时检查时间 |
| GET /api/v1/admin/stats | 无，书源数量、状态与分组 |
| GET /api/v1/admin/sync | 无，最近同步时间、当前状态和历史 |
| GET /api/v1/admin/sources | 无，分页列表含健康状态，可额外按 health 筛选 |
| GET /api/v1/admin/sources/{id} | 无，单条元数据及完整原始 Legado 规则 |
| GET /api/v1/admin/sources/export | 无，支持相同筛选，只导出原始 Legado JSON |
| POST /api/v1/admin/sources | 单个 Legado 对象 |
| PUT /api/v1/admin/sources/{id} | 完整的替换对象 |
| PATCH /api/v1/admin/sources/{id}/enabled | {"enabled": false} |
| POST /api/v1/admin/sources/{id}/health/check | 无，立即复检单个书源，不修改启停 |
| DELETE /api/v1/admin/sources/{id} | 无 |
| POST /api/v1/admin/import?overwrite=false | Legado 数组，上限 32 MiB |
| POST /api/v1/admin/sync | 无，从固定上游同步 |
| GET /api/v1/admin/accounts | 无，列出账号 |
| POST /api/v1/admin/accounts | {"username":"reader","displayName":"读者","password":"your-password"} |
| PATCH /api/v1/admin/accounts/{username} | {"enabled":false} 或 {"password":"new-password"} |

书源列表与导出可用 `q`、`group`、`enabled=true` 或 `false`、`origin=local` 或 `upstream` 筛选。`health` 可用值为 `unchecked`、`healthy`、`temporary`、`needs_repair`、`suspected`、`unsupported`。列表另支持 `page` 和 `pageSize`，默认 1 / 20，单页上限 100。导出加 `download=true` 可下载文件。同一个书源手动复检间隔至少一分钟。

### 读者接口

POST /api/v1/auth/login 接收 username 和 password，登录成功返回 HttpOnly 会话 Cookie。GET /api/v1/auth/session 校验会话。POST /api/v1/auth/logout 注销。以下接口需要该会话。

| 请求 | 用途 |
| --- | --- |
| GET /api/v1/reader/books | 我的书架 |
| POST /api/v1/reader/books/import?filename=book.txt | 以 application/octet-stream 上传 TXT 或 EPUB |
| GET /api/v1/reader/books/{id} | 详情、目录和进度 |
| GET /api/v1/reader/books/{id}/cover | 当前账号书架中的在线书封面，可用时返回图片 |
| GET /api/v1/reader/books/{id}/chapters/{chapter} | 章节纯文本，chapter 从 0 开始 |
| GET /api/v1/reader/books/{id}/offline?from=0&count=8 | TXT / EPUB 离线下载，一次返回最多 8 章 |
| PUT /api/v1/reader/books/{id}/progress | `{"chapter":0,"position":0.5}`。在线书可附 `sourceRevision`，换源后必填。阅读器在在线保存和离线补传时都传 `onlyIfNewer: true` 和 RFC 3339 格式的实际阅读时间 `readAt`。此模式下，若服务端已有更新位置，或补传的旧记录缺少时间且服务端已有进度，返回服务端进度 |
| DELETE /api/v1/reader/books/{id} | 移除书籍 |
| GET /api/v1/reader/sources | 静态 HTML 规则兼容候选书源，仅返回 ID 和名称 |
| GET /api/v1/reader/search?q={keyword} | 聚合搜索，返回 `results`（每组含 `variants` 和加入书架的 ticket）、`available`、`searched`、`failed` |
| GET /api/v1/reader/search/stream?q={keyword} | NDJSON 逐步返回聚合快照。传 `delta=1` 只返回新出现或有变化的书籍。最后一条的 `complete` 为 true |
| GET /api/v1/reader/covers/{ticket} | 搜索结果的封面，使用该结果的可选 `cover` 票据 |
| POST /api/v1/reader/books/online | 传入 `ticket` 和可选的 `alternatives`（同组票据数组）。`preferLonger: true` 时限时并发比较候选目录，优先选章数更多的源。已在书架的书只补充备用源 |
| GET /api/v1/reader/books/{id}/sources | 当前及备用书源。`?refresh=1` 重新查找同一本书的来源 |
| GET /api/v1/reader/books/{id}/sources/stream | NDJSON 先返回已有书源，再逐个返回核验状态和章数。`?refresh=1` 同时查找新来源（推荐用 `POST` 发起写库发现，保留 `GET` 兼容） |
| POST /api/v1/reader/books/{id}/refresh | 绕过目录缓存重新抓取当前在线书源目录，可选附 `sourceRevision`、`chapter`、`position`。目录未变时保留 `sourceRevision` 不作废离线缓存，同时可同步最新进度；返回 `titles`、`changed`、`added` |
| PUT /api/v1/reader/books/{id}/source | 传入 `sourceId` 换源，可附 `sourceRevision`、`chapter`、`position`。成功后 ID 不变，返回新目录与可用的正文预览。传入 `confirmApproximate: false` 时，匹配不确定会返回确认提示 |

## 开发

启动后端用 `make run`，前端首次运行 `npm --prefix web ci`，然后运行 `npm --prefix web run dev`。Vite 默认转发 `/api` 到本地 Go 服务，可用 `LIGHTBOOK_DEV_API` 覆盖。

`make test` 运行 Go 测试（含竞争检测）。`make check` 还会运行前端类型检查和单元测试。`make build` 验证生产前端和 Go 嵌入式构建，PWA 在生产构建上验证。

### 目录与职责

| 位置 | 职责 |
| --- | --- |
| `main.go`、`ingress.go` | 装配服务、管理进程生命周期和回环入口，不放业务逻辑 |
| `internal/httpapi/` | HTTP 路由、会话、请求响应。管理端按账号、书源、健康检查拆分，读者端按鉴权、书架、搜索、换源、封面拆分 |
| `internal/catalog/`、`internal/sourcehealth/` | 前者负责书源的存储、同步和健康记录，后者负责安排检查并调用探测器 |
| `internal/reader/` | 账号和书架、在线阅读。Legado 规则解析、上游 HTTP、搜索、在线书工作流和书架 SQL 分文件维护 |
| `internal/database/`、`web/*.go` | 前者打开 SQLite，后者加载或嵌入已构建的前端资源 |
| `web/src/reader/` | `ReaderApp` 装配路由和书架状态。`browse/` 负责首页、书架、找书，`reading/` 负责阅读器，`offline/` 负责下载和 IndexedDB，`session/` 负责读者登录和跨标签页会话，`shell/` 负责读者外壳和主题 |
| `web/src/admin/` | `AdminApp` 管理登录和会话，`AdminDashboard` 负责页面和请求编排，账号、API 文档、书源工作台各自维护 |
| `web/src/components/`、`web/src/api.ts` | 共享登录外观、字段、HeroUI 薄封装，以及 API 路径和传输。业务类型和状态留在各自目录，共用的账号契约在 `account.ts` |

读者端和管理台只在 `main.tsx` 组装，不能相互导入。前端测试从入口检查普通导入、懒加载和样式导入，防止留下没有生产入口的模块。旧客户端可能仍在调用兼容接口，旧数据库仍需运行迁移，不能仅凭当前页面没有引用就删除。

书源由 [上游仓库](https://github.com/luanmuc/legado-book-sources) 提供，服务不内置上游快照。
