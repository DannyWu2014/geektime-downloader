# geektime-downloader

geektime-downloader 支持下载以下极客时间网站资源。

**极客时间**
- [x] 专栏(PDF/Markdown/音频/EPUB)
- [x] 视频课
- [x] 每日一课
- [x] 大厂案例
- [x] 训练营视频
- [ ] 线下大会

**企业版极客时间**
- [ ] 体系课
- [ ] 每日一课
- [ ] 大厂案例
- [ ] 生态课
- [x] 训练营视频

部分资源暂未支持下载，欢迎PR。


[![go report card](https://goreportcard.com/badge/github.com/nicoxiang/geektime-downloader "go report card")](https://goreportcard.com/report/github.com/nicoxiang/geektime-downloader)
[![MIT license](https://img.shields.io/badge/license-MIT-brightgreen.svg)](https://opensource.org/licenses/MIT)

## Usage

### Prerequisites

- Chrome installed

### Install form source

```bash
# Go 1.16+
go install github.com/nicoxiang/geektime-downloader@latest

# Go version < 1.16
go get -u github.com/nicoxiang/geektime-downloader@latest
```

### Download binary files

See [release page](https://github.com/nicoxiang/geektime-downloader/releases)

### Sample

```bash
## Windows 为例
## Windows 推荐使用 Windows Terminal 打开

## cookie 方式登录
> geektime-downloader.exe --gcid "gcid" --gcess "gcess"
```

### Help

```bash
## Windows 为例

> geektime-downloader.exe -h

Geektime-downloader is used to download geek time lessons

Usage:
  geektime-downloader [flags]

Flags:
      --batch string            批量下载课程列表文件路径(每行一个课程ID、极客时间URL或type:id, 支持#注释)
      --comments int            是否下载评论(0不下载,1下载首页评论,2下载所有评论) (default 1)
      --course-interval int     批量下载时每门课程之间的冷却间隔, 单位为秒, 默认5秒 (default 5)
      --enterprise              是否下载企业版极客时间资源
  -f, --folder string           专栏和视频课的下载目标位置 (default "C:\\Users\\nico\\geektime-downloader")
      --gcess string            极客时间 cookie 值 gcess
      --gcid string             极客时间 cookie 值 gcid
  -h, --help                    help for geektime-downloader
      --interval int            下载资源的间隔时间, 单位为秒, 默认1秒 (default 1)
      --log-level string        日志记录级别(debug, info, warn, error, none) (default "info")
      --output int              专栏的输出内容(1pdf,2markdown,4audio,8epub)可自由组合 (default 1)
      --print-pdf-timeout int   Chrome生成PDF的超时时间, 单位为秒, 默认60秒 (default 60)
      --print-pdf-wait int      Chrome生成PDF前的等待页面加载时间, 单位为秒, 默认5秒 (default 5)
      --progress-db string      批量下载进度 SQLite 数据库路径(默认位于下载目录下的 batch-progress.db)
  -q, --quality string          下载视频清晰度(ld标清,sd高清,hd超清) (default "sd")
      --retry-failed            批量下载时仅重试进度库中未完成或失败的课程
      --skip-embed-video        是否跳过下载图文课程中的视频
```

## Note

### 文件下载目标位置

文件下载目标位置可以通过 help 查看。默认情况下 Windows 位于 %USERPROFILE%/geektime-downloader 下；Unix, 包括 macOS, 位于 $HOME/geektime-downloader 下

### 如何查看课程 ID?

**普通课程：**

打开极客时间[课程列表页](https://time.geekbang.org/resource)，选择你想要查看的课程，在新打开的课程详情 Tab 页，查看 URL 最后的数字，例如下面的链接中 100056701 就是课程 ID：

```
https://time.geekbang.org/column/intro/100056701
```

**训练营课程：**

打开极客时间[训练营课程列表页](https://u.geekbang.org/schedule)，选择你想要查看的课程，在新打开的课程详情 Tab 页，查看 URL ```lesson/```后的数字，例如下面的链接中 419 就是课程 ID：

```
https://u.geekbang.org/lesson/419?article=535616
```

**每日一课课程：**

选择你想要下载的视频，查看 URL ```dailylesson/detail/```后的数字，例如下面的链接中 100122405 就是课程 ID：

```
https://time.geekbang.org/dailylesson/detail/100122405
```

**大厂案例课程：**

选择你想要下载的视频，查看 URL ```qconplus/detail/```后的数字，例如下面的链接中 100110494 就是课程 ID：

```
https://time.geekbang.org/qconplus/detail/100110494
```

**公开课课程：**

选择你想要下载的视频，查看 URL ```opencourse/intro/``` 或 ```opencourse/videointro/```后的数字，例如下面的链接中 100546701 就是课程 ID：

```
https://time.geekbang.org/opencourse/videointro/100546701
```

**其他：**

打开极客时间[我的课程-其他](https://time.geekbang.org/dashboard/course)，选择你想要查看的课程，在新打开的课程详情 Tab 页，查看 URL ```course/intro/``` 最后的数字，例如下面的链接中 100551201 就是课程 ID：

```
https://time.geekbang.org/course/intro/100551201
```

**企业版训练营：**

选择你想要查看的课程，查看 URL ```mall/product/```后的数字，例如下面的链接中 100618109 就是课程 ID：

```
https://b.geekbang.org/mall/product/100618109
```

### 为什么我下载的PDF是空白页?
首先下载课程请保证VPN已关闭。在此前提下如果仍然出现空白页情况，说明后台Chrome网页加载速度较慢，可以尝试加大--print-pdf-wait参数，保证页面完全加载完成后再开始生成PDF。

### 为什么我下载PDF一直提示超时?
首先下载课程请保证VPN已关闭。在此前提下如果下载持续出现超时，有可能是因为课程章节图片等内容较多，生成速度慢，比如课程《AI 绘画核心技术与实战》中的部分章节，可以尝试加大--print-pdf-timeout参数，并耐心等待。

### 如何下载专栏的 Markdown、音频和 EPUB 格式?

默认情况下载专栏的输出内容只有 PDF，可以通过 `--output` 参数按位自由组合输出格式（`1=PDF`、`2=Markdown`、`4=音频`、`8=EPUB`，有效范围 `1~15`）：

| `--output` 值 | 导出内容 |
| :--- | :--- |
| `1` | 仅 PDF（默认） |
| `2` | 仅 Markdown |
| `3` | PDF + Markdown |
| `8` | 仅 EPUB（整本电子书，支持微信读书 3 级目录与标题层次规范化，详见 [docs/epub-spec.md](docs/epub-spec.md)） |
| `10` | Markdown + EPUB |
| `15` | 全部格式（PDF + Markdown + 音频 + EPUB） |

```bash
# 示例：仅导出 EPUB 电子书
geektime-downloader --gcid "$GEEKTIME_GCID" --gcess "$GEEKTIME_GCESS" --output 8

# 示例：同时导出 Markdown + EPUB
geektime-downloader --gcid "$GEEKTIME_GCID" --gcess "$GEEKTIME_GCESS" --output 10
```

Markdown 格式虽然显示效果上不及 PDF，但优势为可以显示完整的代码块（PDF 代码块在水平方向太长时会有缺失）并保留了原文中的超链接。

现在部分新课程的专栏文章中会包含视频，如课程《Kubernetes 入门实战课》等，目前程序会自动下载文章所包含的视频，视频目录在文章所在目录的子目录 videos 下，此类文章PDF的下载会耗费更多时间，请耐心等待。

### 如何批量自动化下载课程列表?

#### 1. 准备课程列表文件

创建一个纯文本文件（例如 `courses.txt`），每行填写一个课程 ID、极客时间 URL 或 `type:id`（支持空行、整行/行内 `#` 注释，自动去重）：

```text
# 普通课程 ID（自动区分文本专栏与视频课）
100056701
100020801

# 直接粘贴极客时间链接（自动识别课程类型）
https://time.geekbang.org/column/intro/100056701
https://time.geekbang.org/course/intro/100551201
https://u.geekbang.org/lesson/419?article=535616
https://time.geekbang.org/dailylesson/detail/100122405
https://time.geekbang.org/qconplus/detail/100110494

# 显式前缀（column / daily / qcon / university / enterprise）
university:419
daily:100122405
qcon:100110494
```

#### 2. 启动批量下载与中断续跑

```bash
# 首次运行 / 中断后原命令直接续跑（文本课导出全部格式，视频课下载高清视频）
geektime-downloader --gcid "$GEEKTIME_GCID" --gcess "$GEEKTIME_GCESS" \
  --batch courses.txt --output 15 --quality hd --interval 2 --course-interval 5

# 仅重试进度库中失败或未完成的课程
geektime-downloader --gcid "$GEEKTIME_GCID" --gcess "$GEEKTIME_GCESS" \
  --batch courses.txt --output 15 --quality hd --retry-failed

# 自定义 SQLite 进度数据库路径（默认位于下载目录下的 batch-progress.db）
geektime-downloader --gcid "$GEEKTIME_GCID" --gcess "$GEEKTIME_GCESS" \
  --batch courses.txt --output 15 --progress-db ./my-progress.db
```

#### 3. 进度追踪、容错与排查

批量下载按顺序串行执行，并自动在下载目录生成 SQLite 进度库（`batch-progress.db`）和实时事件日志（`batch-progress.log`）：

- **单资源容错**：某篇文章的单个资源（如 PDF 超时）失败会记录到进度库并继续其余格式与文章，不会卡死整批任务。
- **致命错误立即熔断**：遇到 **451 限流或 Cookie 失效会立刻中止**并输出未执行列表与失败资源明细。
- **断点快速续跑**：重新执行原命令（或追加 `--retry-failed`）即可自动跳过已完成课程（0 API 请求）和已下载资源；EPUB 打包前会临时缓存文章 HTML 到 `.epub-cache/`，中断续跑时无需重复拉取已缓存文章，打包完成后自动清理缓存。
- **实时查看日志与 SQL 排查**：
  ```bash
  # 实时跟踪下载事件
  tail -f ~/geektime-downloader/batch-progress.log

  # 查看各门课程总体进度
  sqlite3 ~/geektime-downloader/batch-progress.db \
    "SELECT course_key, title, status, error, updated_at FROM course_progress ORDER BY updated_at DESC;"

  # 查看具体失败的资源明细
  sqlite3 ~/geektime-downloader/batch-progress.db \
    "SELECT course_key, article_id, resource, article_title, error FROM resource_progress WHERE status='failed';"
  ```

### 退出程序和继续下载

Ctrl + C 退出程序。如果选择“下载所有”后中断程序，可重新进入程序继续下载。
