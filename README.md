# cqooc-cli

Repo: <https://github.com/yuanycr/cqooc-cli>


重庆智慧教育平台（`www.cqooc.com` / `higher.cq.smartedu.cn`）课程工具，Go 重写版，**零第三方依赖**。

两个独立开关，编号规则一致：

- **`videoModel`** 刷课：`0` 不刷 / `1` 普通（按真实时长）/ `2` 暴力（秒刷）
- **`replyModel`** 回帖：`0` 不回 / `1` 本地清单 / `2` AI 生成

## 构建

```bash
go build -o cqooc-cli.exe .
```

只有标准库，`GOPROXY=off` 也能构建。产物约 10 MB。

## 快速开始

三个入口，按需要选：

| 入口 | 作用 |
|---|---|
| **`启动.bat`** | 双击直接按 `cqooc.json` 执行（刷课+回帖），3 秒倒计时可 Ctrl+C 取消 |
| **`菜单.bat`** | 交互菜单：登录 / 看课程 / 刷课 / 回帖 / 选课程 |
| **`配置生成器.html`** | 浏览器打开的图形化配置生成器：可导入已有配置修改，也可从零填，最后下载 `cqooc.json` |

菜单长这样：

```
   cqooc-cli  重庆智慧教育平台课程工具
  配置：刷课=不刷　回帖=不回帖　API=已填　全部课程

   1  登录
   2  查看课程列表        （拿 KCID）
   3  查看章节树
   4  查看课时进度
   5  刷课
   6  回帖                （AI 生成）
   7  查看讨论状态
   8  选择要刷的课程
   9  打开配置文件
   0  退出
```

命令行方式：

```bash
cqooc-cli.exe init          # 生成 cqooc.json
# 编辑 cqooc.json 填账号密码
cqooc-cli.exe login         # 登录，token 缓存到 .cqooc-state-<user>.json
cqooc-cli.exe courses       # 看课程，拿到 KCID
cqooc-cli.exe tree <KCID>   # 看章节树
cqooc-cli.exe run  <KCID> --max 5   # 先刷 5 个试试
```

> 菜单脚本两个注意点：`cqooc.ps1` 存成 **UTF-8 with BOM**（否则 Windows
> PowerShell 会按 GBK 读，中文注释导致语法错）；`.bat` 必须用
> **CRLF** 行尾且内容保持 ASCII（LF 或中文会让 cmd 解析错乱）。

## 配置

```jsonc
{
  "accounts": [{"name": "主账号", "username": "账号", "password": "密码", "host": ""}],

  // 刷课
  "videoModel": 2,
  "step": 5,
  "speed": 1.0,
  "jitter": 0.15,
  "delayMs": 2000,
  "heartbeat": true,
  "maxNodes": 0,

  // 回帖（与刷课独立）
  "replyModel": 0,
  "replyMinSec": 30,
  "replyMaxSec": 90,

  "includeCourses": [],
  "excludeCourses": [],

  "ai": {
    "baseUrl": "https://api.deepseek.com/v1",
    "apiKey": "sk-xxxx",
    "model": "deepseek-chat",
    "temperature": 0.9,
    "minLen": 40,
    "maxLen": 400,
    "maxTokens": 0,
    "retry": 3
  }
}
```

| 字段 | 说明 |
|---|---|
| **`videoModel`** | 刷课开关：`0` 不刷 / `1` 普通（真实时长）/ `2` 暴力（秒刷）/ `3` 多任务点（并发） |
| **`replyModel`** | 回帖开关：`0` 不回 / `1` 本地清单 / `2` AI 生成 |
| `step` | 普通模式每次上报的秒数，默认 5（与真实前端一致） |
| `speed` | 普通模式倍速，`1.0` 为真实速度 |
| `jitter` | **上报间隔抖动比例**，`0.15` 表示 ±15%，另含 3% 概率模拟播放卡顿 |
| `delayMs` | 两个课件之间的间隔，建议 ≥ 2000 |
| `heartbeat` | 是否每 25 秒打一次在线心跳 |
| `maxNodes` | 单课最多处理节点数，`0` 不限 |
| `parallel` | 多任务点并发数，`videoModel=3` 时生效（默认 4） |
| `replyMinSec` / `replyMaxSec` | 回帖间隔区间 |
| `ai` | AI 生成配置（OpenAI 兼容接口），`replyModel=1` 时必需 |

刷课与回帖**完全独立**：可以只刷课、只回帖、两者都做，也可以都关掉。

`host` 留空用 `https://www.cqooc.com`；职教节点填 `https://vocational.cq.smartedu.cn`。

## 命令

| 命令 | 说明 |
|---|---|
| `init` | 生成配置模板 |
| `login` | 登录并缓存 token（含 userId） |
| `courses` | 列出课程（ID / 状态 / 名称 / 学校） |
| `tree <KCID>` | 章节树 + 视频/文档总时长 |
| `run <KCID> [--video 0\|1\|2] [--reply 0\|1\|2] [--max N] [--dry]` | 按配置执行：刷课 + 回帖 |
| `progress <KCID>` | 课时进度（JD 百分比） |
| `forum <KCID>` | 讨论话题，标记 `OK`/`TODO` |
| `replyall <KCID> [--dry]` | 只回帖（AI 生成，未回复的话题全部处理） |

`run` 是幂等的：先拉全课进度，`JD>=95` 的节点自动跳过，中断可重跑。
回帖同样幂等：已发过帖的话题会自动跳过。

三种典型组合：

```bash
# 只刷课
cqooc-cli.exe run <KCID> --video 2 --reply 0

# 只回帖（不动视频进度）
cqooc-cli.exe run <KCID> --video 0 --reply 1

# 两件事都做
cqooc-cli.exe run <KCID> --video 2 --reply 2 --dry   # 先空跑看回帖内容
cqooc-cli.exe run <KCID>                              # 按配置执行
```

## 登录状态

token 缓存在 `.cqooc-state-<账号>.json`。**没有缓存时会自动登录**，不用手动先跑 `login`：

```
[23:41:27] [cqooc][123456] 未找到登录状态，正在自动登录…
[23:41:28] [cqooc][123456] 生效设置：刷课=暴力(秒刷)｜回帖=不回｜干跑=false
```

如果 token 过期导致接口返回 401，会明确提示重新登录：

```
错误：登录状态已失效，请先执行：cqooc-cli.exe login
```

## 日志

所有输出带时间戳与账号前缀，同时写控制台和 `logs/` 目录。

**每次运行生成一个独立文件**（`cqooc-20261213-234146.log`），不会把多次运行混在一起；
同一秒内重启会自动加序号 `-1`、`-2`，启动时打印的路径与实际文件一致：

```
[2026-12-10 00:20:06] [cqooc][123456] [示例课程] 获取课程章节成功，待处理 155 个课件
[2026-12-10 00:20:06] [cqooc][123456] 【示例课程】【第10章：示例章节】【示例课件】 >>> 提交状态：false 观看时间：5/13 观看进度：38.46%
[2026-12-10 00:20:12] [cqooc][123456] 【示例课程】【第10章：示例章节】【示例课件】 >>> 提交状态：false 观看时间：10/13 观看进度：76.92%
[2026-12-10 00:20:16] [cqooc][123456] 【示例课程】【第10章：示例章节】【示例课件】 >>> 提交状态：true 观看时间：13/13 观看进度：100.00%
[2026-12-10 00:20:16] [cqooc][123456] [示例课程] 刷课结束：完成 1｜跳过 0｜失败 0
```

```
cqooc-cli/
└── logs/
    ├── cqooc-20261213-234146.log
    ├── cqooc-20261213-234513.log
    └── cqooc-20261213-235002.log
```

| 级别 | 前缀 |
|---|---|
| 普通 | `[cqooc][账号]` |
| 警告 | `[cqooc][账号] [警告]` |
| 错误 | `[cqooc][账号] [错误]` |

启动时会打印本次日志文件路径，方便事后翻查。

## 三种刷课模式

| videoModel | 行为 | 适合 |
|---|---|---|
| `1` 普通 | 每 5 秒上报一次，跟真实播放一致 | 最不容易被发现 |
| `2` 暴力 | 一次性上报到总时长 | 快，几十秒一门课 |
| `3` 多任务点 | 同时推进 N 个课件（`parallel`） | 既想真实时长又想快 |

多任务点模式把「等待」叠起来：4 个 10 分钟的视频并行跑，
总耗时从 40 分钟缩到 10 分钟。每条上报仍按 `step` 节流，只是等待重叠。

```bash
cqooc-cli.exe run --video 3 A1B2C3D4E5F6        # 默认 4 并发
```

并发时日志会交错出现：

```
[00:40:31] 【…】【动画案例——火生土】 >>> 提交状态：false 观看时间：5/16 31.25%
[00:40:31] 【…】【动画案例——土生金】 >>> 提交状态：false 观看时间：5/16 31.25%
[00:40:31] 【…】【《五行学说》教学视频】 >>> 提交状态：false 观看时间：148/685 21.61%
```

## 回帖内容：全部由 AI 现写

话题标题从平台拉，内容由模型当场生成——不存在任何预先写好的清单，
所以同一套配置可以直接用在任何课程上。

```bash
# 先空跑看看它写什么（不会发送）
cqooc-cli.exe replyall <KCID> --dry

# 满意再真发（所有未回复的话题都会被处理）
cqooc-cli.exe replyall <KCID>
```

回帖与刷课**并发**执行，不会等刷完几小时才开始；
话题顺序按**章节目录**走（课件后面的讨论节点就是下一个）。

生成时会把三个东西一起传给模型：

| 传入 | 例子 | 作用 |
|---|---|---|
| 课程名 | 示例课程 | 让回复对上课程语境 |
| 话题标题 | 实操 | 主题 |
| **话题正文** | 进行揉法实操，并与同学交流经验 | **区分同名话题** |

第三项是必需的——课程里常有四五个都叫「实操」「体会」「讨论」的话题，
只传标题的话模型会猜，结果四条都变成摸脉。带上正文就能分出
揉法/击法/拿法/擦法。

人设、字数、AI 腔检测见下一节。

## 普通模式的抖动

真实播放器的上报由 `timeupdate` 事件驱动，间隔本就有毫秒级抖动；
固定 5.000 秒的等距上报反而是明显的机器特征。

`runner.nextInterval()` 因此做了两件事：

1. 在基准间隔上叠加 `±jitter` 的均匀扰动（默认 ±15%）
2. 以 3% 概率模拟一次「播放卡顿」，多等 1~3 个步长

见 `internal/runner/runner_test.go`：有抖动时间隔取值超过 100 种，
无抖动 / 倍速 / 步长三个方向的基准行为均有断言保护。

## 目录

```
main.go                        CLI、配置、状态缓存
internal/api/cqooc/client.go   HTTP 层：/api 前缀、ts+sg 签名、AES-256-CBC 解密
internal/api/cqooc/api.go      接口层：登录/课程/章节/进度/学习三段式/心跳/讨论
internal/runner/runner.go      两档模式的执行器
```

## 协议要点（踩过的坑）

1. 每个请求带 `ts`（毫秒）+ `sg`（MD5）：
   - `/pub/*` → `MD5("/api"+path+"**2ooc&#(?^&("+ts)`
   - 已登录 → `MD5(token+"_2Cqooc&#(*@&("+ts)`
   - 未登录 → `MD5("")`
2. 响应 `result` 是 **base64 的 AES-256-CBC 密文**，两对密钥：
   - 登录：`6$0H_3p4$51589O%0KdO?1236.*?89$@` / `6012785901066678`
   - 业务：`0$0H_3p4$567890F0Kd0?123456789$@` / `0012345900000678`
3. `start` 返回的 **`BC` 不是断点**（恒等于 `ZSC-1`），进度只能看
   `/student/course/lesson/progress` 的 `JD`（百分比）。
4. `ZSC` / `SPSC` 在 JSON 里是**字符串**，`Num` 类型已兼容。
5. 写接口成功时返回**空 body**，不能当失败。
6. 极短节点（<10 秒，如 8 秒动画案例）不计入进度，`runner` 已跳过。
7. 课程成绩（`DF`/`CJ`）是**批处理**算的，不会实时变；进度/JD/回帖数是实时的。

## 未实现

- **AI 答题**（作业/测试）：`Works/DoWork/Exams/DoExam` 没有实现。
  巩固训练是 PDF 附件题，课后测试需先打通 `result/info` 参数；
  按需求方决定，这两项人工完成。
- 多账号并发：配置是数组，但当前只取第一个账号。
- 代理：`api.NewClient` 支持传入自定义 `http.Client`，CLI 尚未暴露。