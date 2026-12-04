# EPUB 导出规范与标题映射规则

本文档定义了 `geektime-downloader` 导出极客时间图文专栏为 `.epub` 电子书的格式规范、标题层次映射规则、HTML 清洗策略以及微信读书（WeRead）兼容性约定，便于后续查验、排障和迭代调整。

---

## 1. CLI 位掩码与导出行为

### 1.1 `--output` 位掩码定义

| 位值 | 二进制 | 输出格式 | 说明 |
| :--- | :--- | :--- | :--- |
| `1` | `0001` | PDF | 单篇文章独立输出（默认） |
| `2` | `0010` | Markdown | 单篇文章独立输出 |
| `4` | `0100` | Audio (MP3) | 单篇文章独立输出 |
| `8` | `1000` | EPUB | 电子书格式输出 |

- 有效取值范围：`1` ~ `15`（可自由按位组合，例如 `--output 8` 仅导出 EPUB，`--output 10` 同时导出 Markdown + EPUB，`--output 15` 导出全部格式）。

### 1.2 下载场景与输出路径

- **下载当前专栏所有文章（`DownloadAll`）**：
  - 遍历专栏所有文章，收集每篇文章的 HTML 内容（与其他格式共享同一次 `V1ArticleInfo` 请求，避免重复触发限流）。
  - 全部拉取完成后，打包输出为单本完整电子书：`<downloadFolder>/<专栏名>/<专栏名>.epub`。
  - 当仅开启 EPUB 且未开启其他格式时，若目标 `.epub` 文件已存在则跳过；若与其他格式组合，按各格式自身跳过逻辑处理，只要包含 EPUB 则重新生成最新 `.epub`（当前版本不支持断点续传）。
- **下载单篇文章（`DownloadArticle`）**：
  - 将选中的单篇文章打包为独立 `.epub`：`<downloadFolder>/<专栏名>/<文章名>.epub`（便于单篇试读或验证排版）。

---

## 2. EPUB 内部包结构（EPUB 2 + EPUB 3 混合兼容）

采用纯 Go 标准库 `archive/zip` 构建，同时提供 `toc.ncx`（EPUB 2）与 `nav.xhtml`（EPUB 3），确保微信读书、Apple Books、Kindle 转换工具及 Calibre 均能正确解析目录与封面。

```text
<book>.epub
├── mimetype                     # 首个 ZIP 条目，无压缩 (zip.Store)，内容固定为 "application/epub+zip"
├── META-INF/
│   └── container.xml            # 指向 OEBPS/content.opf
└── OEBPS/
    ├── content.opf              # 书目元数据、manifest、spine、guide
    ├── toc.ncx                  # EPUB 2 嵌套目录（微信读书核心目录源）
    ├── nav.xhtml                # EPUB 3 嵌套导航目录
    ├── styles/
    │   └── main.css             # 微信读书适配样式表
    ├── images/
    │   ├── cover.<ext>          # 封面图（若专栏提供）
    │   └── img_<n>.<ext>        # 正文内嵌图片（按 URL 去重）
    └── text/
        ├── cover.xhtml          # 封面页（有封面图时生成）
        ├── titlepage.xhtml      # 书名扉页（书名、副标题、作者、简介）
        ├── part_001.xhtml       # 章节扉页（仅当专栏存在章节分组时生成）
        ├── article_001.xhtml    # 第 1 篇文章
        └── ...
```

---

## 3. 书目元数据映射

数据源来自极客时间接口 `V3ColumnInfoPath`（`/serv/v3/column/info`）：

| EPUB 元数据 | OPF 字段 | 极客时间 API 字段 | 降级策略 |
| :--- | :--- | :--- | :--- |
| 书名 | `<dc:title>` | `data.title` | 必填 |
| 作者 | `<dc:creator>` | `data.author.name` | 为空时填 `"极客时间"` |
| 语言 | `<dc:language>` | 固定 `zh-CN` | — |
| 唯一标识 | `<dc:identifier>` | `urn:geektime:course:<courseID>` | 单篇模式用 `urn:geektime:article:<aid>` |
| 简介 | `<dc:description>` | `data.subtitle` / `data.author.intro` | 为空则省略 |
| 出版方 | `<dc:publisher>` | 固定 `"极客时间"` | — |
| 封面图 | EPUB 2 `<meta name="cover" content="cover-image"/>` + EPUB 3 `properties="cover-image"` | 优先 `data.cover.rectangle`，其次 `data.cover.square` | 下载失败或为空时跳过封面页，不阻塞导出 |

---

## 4. 三级目录与标题层次映射规则

### 4.1 目录层级结构

通过 `/serv/v1/chapters` 获取专栏章节列表，并结合文章列表中的 `chapter_id` 进行归组。

#### 情况 A：专栏存在有效章节分组（3 级目录）

```text
L1: 章节名（Chapter）              -> text/part_001.xhtml
  └── L2: 文章标题（Article）      -> text/article_001.xhtml
        └── L3: 文内一级小节       -> text/article_001.xhtml#sec-1
```

- 章节顺序按 `/serv/v1/chapters` 返回顺序与文章出现顺序保持一致；若某篇文章的 `chapter_id` 未命中任何章节（如开篇词/加餐），直接挂载在 L1（与章节平级），其文内一级小节挂载在其下方作为 L2。
- 每个有效章节生成简洁的章节扉页 `part_XXX.xhtml`（仅含 `<h1 class="part-title">`），确保在微信读书点击一级目录可直接跳转到该章起始页。

#### 情况 B：专栏无章节分组 / 接口无数据 / 单篇导出（2 级目录）

```text
L1: 文章标题（Article）            -> text/article_001.xhtml
  └── L2: 文内一级小节             -> text/article_001.xhtml#sec-1
```

### 4.2 正文 HTML 标题归一化公式

极客时间不同作者正文内可能混用 `<h1>`、`<h2>`、`<h3>` 甚至跳级。为保证每篇文章的视觉层级和目录提取严格一致，执行以下归一化流程：

1. **固定文章主标题**：每篇 `article_XXX.xhtml` 顶部统一生成：
   ```xhtml
   <h1 class="article-title">文章标题</h1>
   ```
2. **扫描正文最小标题级别**：遍历文章正文 DOM 中所有 `<h1>` ~ `<h6>` 节点，计算非空标题中的最小级别 `minLevel`（如正文只用了 `<h3>` 和 `<h4>`，则 `minLevel = 3`；若用了 `<h1>` 和 `<h2>`，则 `minLevel = 1`）。
3. **重映射公式**：
   ```text
   newLevel = min(6, (oldLevel - minLevel) + 2)
   ```
   - 效果：正文最高级标题一律映射为 **`<h2>`**，次级映射为 **`<h3>`**，再次级映射为 **`<h4>`**，依次类推，最大封顶 **`<h6>`**。
   - 示例：
     - 原文 `h1 / h2 / h3` → 映射为 `h2 / h3 / h4`
     - 原文 `h2 / h3` → 保持 `h2 / h3`
     - 原文 `h3 / h4` → 提升为 `h2 / h3`
4. **目录提取与锚点注入**：
   - 仅将归一化后的 **`<h2>`**（即正文最高级小节）纳入目录（作为文章的下一级目录节点），避免目录过深在微信读书侧边栏中难以浏览。
   - 为每个纳入目录的 `<h2>` 注入唯一锚点 `id="sec-<index>"`（从 `1` 递增），目录项 `src`/`href` 指向 `text/article_XXX.xhtml#sec-<index>`。
   - 标题文本提取时自动压缩首尾空白和内部连续空白；空白标题不纳入目录。

---

## 5. HTML → 严格 XHTML 清洗规则

使用 `golang.org/x/net/html` 解析原始 HTML 片段，遍历 DOM 并输出严格符合 XML 1.0 规范的 XHTML：

| 元素类型 | 处理规则 |
| :--- | :--- |
| `<script>`, `<style>`, `<noscript>`, `<iframe>`, `<object>`, `<embed>`, `<form>`, `<input>`, `<button>` | 直接移除（含子树） |
| `<video>` | 替换为提示块 `<p class="media-placeholder">[内嵌视频，请在原课程中观看]</p>` |
| `<audio>` | 替换为提示块 `<p class="media-placeholder">[内嵌音频，请在原课程中收听]</p>` |
| 自闭合空标签（`br`, `hr`, `img`, `col`, `wbr`） | 输出标准 XML 自闭合形式（如 `<br/>`, `<hr/>`, `<img .../>`） |
| 属性过滤 | 仅保留安全语义属性：`href`（仅 `http://`/`https://`/`mailto:`/`#`）、`src`、`alt`、`title`、`id`、`colspan`、`rowspan`、`class`（仅白名单或内部生成类）；**剥离所有 `style`、`onclick`、`data-*`、`width`/`height` 等内联属性**，防止破坏微信读书主题切换与自适应排版 |
| 代码块 `<pre><code>` | 保留原始换行与缩进；移除行号干扰节点（若无则原样保留纯文本与内联格式） |
| 表格 `<table>` | 保留 `thead`/`tbody`/`tr`/`th`/`td` 及 `colspan`/`rowspan` |
| 特殊字符转义 | 文本节点与属性值严格按 XML 规则转义 `&`, `<`, `>`, `"` |
| 控制字符 | 过滤 XML 1.0 非法控制字符（保留 `\t`, `\n`, `\r`） |

---

## 6. 图片内嵌规范

1. 提取所有有效 `<img>` 的 `src`（兼容 `data-savepage-src` / `src`，忽略 `data:` 空占位或无效 URL）。
2. 使用 HTTP GET（带 `Origin: https://time.geekbang.org` 与标准 `User-Agent`）下载图片字节到内存，同一本书内按 URL 去重。
3. **MIME 类型与扩展名判定**：
   - 优先使用 `http.DetectContentType` / 响应头 `Content-Type` 识别真实图片类型（`image/jpeg`, `image/png`, `image/gif`, `image/webp`, `image/svg+xml`），其次回退到 URL 路径扩展名（去除 `?query` 参数）。
4. 打包至 `OEBPS/images/img_<seq>.<ext>`，并在 `content.opf` 的 `<manifest>` 中声明对应 `media-type`。
5. 单张图片下载失败时记录 warning 日志并保留 alt 文本占位（`<p class="media-placeholder">[图片加载失败]</p>`），不因单张失效图导致整本书导出失败。

---

## 7. 微信读书 CSS 排版规范（`OEBPS/styles/main.css`）

- **主题自适应**：**不设置** `body` 的 `color` 与 `background-color`，交由微信读书日间/夜间/护眼模式自动控制。
- **标题视觉层次**：
  - `.part-title`（L1 章扉页）：居中、大字号（`1.6em`）、上下留白、底部细分隔线。
  - `.article-title`（文章主标题 `<h1>`）：`1.45em`、加粗、段后底边框留白。
  - `h2`（文内一级小节）：`1.2em`、加粗、左侧 `3px` 装饰竖线 + `padding-left: 0.5em`、明显段前距（`1.4em`）。
  - `h3`（文内次级小节）：`1.08em`、加粗、段前距 `1.1em`。
  - `h4`~`h6`：`1em`、加粗。
- **正文与段落**：`line-height: 1.75; margin: 0.7em 0;`，不做首行缩进（技术类文章含大量代码与列表，现代段落间距更易读）。
- **代码块**：`background-color: rgba(128, 128, 128, 0.1); border-radius: 4px; padding: 0.75em; font-family: monospace; font-size: 0.85em; white-space: pre-wrap; word-break: break-word;`。
- **引用块**：`border-left: 3px solid rgba(128, 128, 128, 0.4); background-color: rgba(128, 128, 128, 0.06); padding: 0.5em 0.9em; margin: 0.8em 0;`。
- **图片**：`max-width: 100%; height: auto; display: block; margin: 0.8em auto;`。
- **表格**：`border-collapse: collapse; width: 100%; margin: 1em 0; font-size: 0.9em;`，单元格 `border: 1px solid rgba(128, 128, 128, 0.35); padding: 0.4em 0.6em;`。
