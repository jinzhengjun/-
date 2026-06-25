# 双色球号码监控系统

一个使用 Go 编写的双色球号码监控 Web 小项目。

## 功能

- 用户录入一组或多组双色球号码
- 自动校验红球、蓝球规则
- 每天早上 8 点自动拉取公开开奖数据
- 自动比对用户号码是否中奖
- 记录命中红球数、蓝球是否命中、中奖等级、中奖金额
- Web 页面展示号码、开奖记录、中奖结果
- 支持手动执行一次监控任务，方便测试

## 技术栈

- Go 1.22+
- Gin Web 框架
- GORM ORM
- SQLite 数据库（纯 Go 驱动，不依赖 CGO / GCC）
- robfig/cron 定时任务
- 原生 HTML/CSS/JavaScript 前端

## 目录结构

```text
ssq-monitor/
├── go.mod
├── main.go
├── README.md
├── .gitignore
├── templates/
│   └── index.html
└── static/
    └── style.css
```

## 启动方式

进入项目目录：

```bash
cd ssq-monitor
```

安装依赖：

```bash
go mod tidy
```

启动服务：

```bash
go run main.go
```

浏览器访问：

```text
http://localhost:3080
```

## 使用方式

在页面输入号码，每行一组：

```text
01 05 09 12 22 31 + 08
03 07 11 16 25 30 + 12
01,02,03,04,05,06,07
```

点击“保存号码”。

点击“立即执行监控”，系统会马上拉取最新一期开奖数据并完成比对。

系统每天早上 8 点也会自动执行一次。

## 数据库

项目默认使用 SQLite。

启动后会自动生成：

```text
ssq_monitor.db
```

主要表：

- `tickets`：用户号码
- `draws`：开奖记录
- `match_results`：中奖比对结果

## 中奖规则

- 6 红 + 蓝：一等奖，浮动奖金，从开奖接口读取
- 6 红：二等奖，浮动奖金，从开奖接口读取
- 5 红 + 蓝：三等奖，3000 元
- 5 红 或 4 红 + 蓝：四等奖，200 元
- 4 红 或 3 红 + 蓝：五等奖，10 元
- 只中蓝球：六等奖，5 元

## Windows / CGO 说明

本版本已经将 SQLite 驱动替换为：

```go
import "github.com/glebarez/sqlite"
```

它是纯 Go SQLite 驱动，不依赖 `CGO_ENABLED=1`，也不需要安装 gcc。  
如果你之前运行旧版本遇到下面错误：

```text
Binary was compiled with 'CGO_ENABLED=0', go-sqlite3 requires cgo to work
```

请使用本压缩包覆盖旧代码，重新执行：

```bash
go mod tidy
go run main.go
```

## 注意事项

1. 本项目只用于学习与号码开奖监控，不提供任何预测、推荐、投注功能。
2. 开奖数据来自公开接口，若对方接口变更、限制访问或网络异常，需要调整 `FetchLatestDraw()` 中的数据源。
3. 生产环境建议增加登录认证、日志文件、接口限流、异常通知等能力。
