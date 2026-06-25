package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/robfig/cron/v3"
	"gorm.io/gorm"
)

var db *gorm.DB

// Ticket 用户录入的一组双色球号码。
type Ticket struct {
	ID         uint      `gorm:"primaryKey" json:"id"`
	Name       string    `json:"name"`
	RedNumbers string    `json:"red_numbers"` // 格式：01,05,09,12,22,31
	BlueNumber string    `json:"blue_number"` // 格式：08
	CreatedAt  time.Time `json:"created_at"`
}

// Draw 开奖记录。
type Draw struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	Issue       string    `gorm:"uniqueIndex" json:"issue"` // 期号
	DrawDate    string    `json:"draw_date"`
	RedNumbers  string    `json:"red_numbers"`
	BlueNumber  string    `json:"blue_number"`
	SalesAmount string    `json:"sales_amount"`
	PoolAmount  string    `json:"pool_amount"`
	PrizeJSON   string    `json:"prize_json"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// MatchResult 号码与某期开奖的比对结果。
type MatchResult struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	TicketID    uint      `gorm:"uniqueIndex:idx_ticket_draw" json:"ticket_id"`
	DrawID      uint      `gorm:"uniqueIndex:idx_ticket_draw" json:"draw_id"`
	RedHit      int       `json:"red_hit"`
	BlueHit     bool      `json:"blue_hit"`
	PrizeLevel  string    `json:"prize_level"`
	PrizeAmount int64     `json:"prize_amount"`
	CheckedAt   time.Time `json:"checked_at"`

	Ticket Ticket `gorm:"foreignKey:TicketID" json:"ticket"`
	Draw   Draw   `gorm:"foreignKey:DrawID" json:"draw"`
}

type CreateTicketRequest struct {
	Name    string   `json:"name"`
	Numbers []string `json:"numbers"`
}

type ApiResponse struct {
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
	Data    any    `json:"data,omitempty"`
}

// 中国福利彩票公开开奖接口返回结构。
type CWLResponse struct {
	State   int       `json:"state"`
	Message string    `json:"message"`
	Result  []CWLDraw `json:"result"`
}

type CWLDraw struct {
	Name        string       `json:"name"`
	Code        string       `json:"code"`
	Date        string       `json:"date"`
	Week        string       `json:"week"`
	Red         string       `json:"red"`
	Blue        string       `json:"blue"`
	Sales       string       `json:"sales"`
	PoolMoney   string       `json:"poolmoney"`
	PrizeGrades []PrizeGrade `json:"prizegrades"`
}

type PrizeGrade struct {
	Type      any `json:"type"`
	TypeNum   any `json:"typenum"`
	TypeMoney any `json:"typemoney"`
}

func main() {
	initDB()
	startCron()

	// 初始化 Gin 路由
	r := gin.Default()
	// 静态文件目录
	r.Static("/static", "./static")
	// 加载 HTML 模板
	r.LoadHTMLGlob("templates/*")

	r.GET("/", func(c *gin.Context) {
		c.HTML(http.StatusOK, "index.html", nil)
	})

	// API 路由
	api := r.Group("/api")
	{
		api.POST("/tickets", createTickets)
		api.GET("/tickets", listTickets)
		api.DELETE("/tickets/:id", deleteTicket)

		api.GET("/draws", listDraws)
		api.GET("/results", listResults)

		// 手动执行一次监控，便于测试。
		api.POST("/jobs/run-now", func(c *gin.Context) {
			if err := RunMonitorJob(); err != nil {
				c.JSON(http.StatusInternalServerError, ApiResponse{Error: err.Error()})
				return
			}
			c.JSON(http.StatusOK, ApiResponse{Message: "执行成功"})
		})
	}

	log.Println("服务已启动：http://localhost:3080")
	if err := r.Run(":3080"); err != nil {
		log.Fatal(err)
	}
}

// FetchLatestDraw 获取最新一期双色球开奖信息。
func FetchLatestDraw() (*Draw, error) {
	apiURL := "https://www.cwl.gov.cn/cwl_admin/front/cwlkj/search/kjxx/findDrawNotice?name=ssq&issueCount=1&pageNo=1&pageSize=1&systemType=PC"
	homeURL := "https://www.cwl.gov.cn/"

	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Jar: jar, Timeout: 15 * time.Second}

	// 先访问首页以建立 cookie
	reqHome, err := http.NewRequest(http.MethodGet, homeURL, nil)
	if err != nil {
		return nil, err
	}
	reqHome.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/115.0.0.0 Safari/537.36")
	reqHome.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	reqHome.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	reqHome.Header.Set("Connection", "keep-alive")

	respHome, err := client.Do(reqHome)
	if err != nil {
		return nil, err
	}
	io.Copy(io.Discard, respHome.Body)
	respHome.Body.Close()

	// 再请求 API，带上常见浏览器头
	req, err := http.NewRequest(http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/115.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Referer", homeURL)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.Header.Set("Connection", "keep-alive")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("开奖数据请求失败，状态码：%d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var data CWLResponse
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, fmt.Errorf("开奖数据解析失败：%w", err)
	}

	if len(data.Result) == 0 {
		return nil, errors.New("未获取到最新开奖数据")
	}

	row := data.Result[0]
	prizeJSON, _ := json.Marshal(row.PrizeGrades)

	return &Draw{
		Issue:       row.Code,
		DrawDate:    row.Date,
		RedNumbers:  NormalizeNumberString(row.Red),
		BlueNumber:  PadNumber(row.Blue),
		SalesAmount: row.Sales,
		PoolAmount:  row.PoolMoney,
		PrizeJSON:   string(prizeJSON),
	}, nil
}

func initDB() {
	var err error
	db, err = gorm.Open(sqlite.Open("ssq_monitor.db"), &gorm.Config{})
	if err != nil {
		panic(err)
	}

	if err := db.AutoMigrate(&Ticket{}, &Draw{}, &MatchResult{}); err != nil {
		panic(err)
	}
}

// startCron 启动定时任务。
func startCron() {
	// 加载时区信息
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.Local
	}

	// 创建 Cron 任务
	c := cron.New(cron.WithLocation(loc))

	// 每天早上 9:30 点执行一次。
	_, err = c.AddFunc("30 9 * * *", func() {
		log.Println("开始执行双色球监控任务")
		if err := RunMonitorJob(); err != nil {
			log.Println("双色球监控任务失败：", err)
			return
		}
		log.Println("双色球监控任务完成")
	})

	if err != nil {
		panic(err)
	}

	c.Start()
}

func createTickets(c *gin.Context) {
	var req CreateTicketRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, ApiResponse{Error: "参数错误"})
		return
	}

	if len(req.Numbers) == 0 {
		c.JSON(http.StatusBadRequest, ApiResponse{Error: "请至少输入一组号码"})
		return
	}

	baseName := strings.TrimSpace(req.Name) // 去除首尾空格
	if baseName == "" {
		baseName = "我的号码"
	}

	var saved []Ticket
	for i, raw := range req.Numbers {
		reds, blue, err := ParseTicketNumber(raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, ApiResponse{
				Error: fmt.Sprintf("第 %d 组号码格式错误：%s", i+1, err.Error()),
			})
			return
		}

		name := baseName
		if len(req.Numbers) > 1 {
			name = fmt.Sprintf("%s-%d", baseName, i+1)
		}

		ticket := Ticket{
			Name:       name,
			RedNumbers: strings.Join(reds, ","),
			BlueNumber: blue,
		}

		if err := db.Create(&ticket).Error; err != nil {
			c.JSON(http.StatusInternalServerError, ApiResponse{Error: "保存失败"})
			return
		}

		saved = append(saved, ticket)
	}

	c.JSON(http.StatusOK, ApiResponse{Message: "保存成功", Data: saved})
}

func listTickets(c *gin.Context) {
	var list []Ticket
	db.Order("id desc").Find(&list)
	c.JSON(http.StatusOK, list)
}

func deleteTicket(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		c.JSON(http.StatusBadRequest, ApiResponse{Error: "缺少号码 ID"})
		return
	}

	if err := db.Delete(&Ticket{}, id).Error; err != nil {
		c.JSON(http.StatusInternalServerError, ApiResponse{Error: "删除失败"})
		return
	}

	// 删除关联结果，避免页面显示孤立数据。
	db.Where("ticket_id = ?", id).Delete(&MatchResult{})
	c.JSON(http.StatusOK, ApiResponse{Message: "删除成功"})
}

func listDraws(c *gin.Context) {
	var list []Draw
	db.Order("issue desc").Limit(50).Find(&list)
	c.JSON(http.StatusOK, list)
}

func listResults(c *gin.Context) {
	var list []MatchResult
	db.Preload("Ticket").Preload("Draw").Order("id desc").Limit(200).Find(&list)
	c.JSON(http.StatusOK, list)
}

// RunMonitorJob 拉取最新开奖数据，并对所有用户号码进行比对。
func RunMonitorJob() error {
	latest, err := FetchLatestDraw()
	if err != nil {
		return err
	}

	var draw Draw
	err = db.Where("issue = ?", latest.Issue).First(&draw).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if err := db.Create(latest).Error; err != nil {
			return err
		}
		draw = *latest
	} else if err != nil {
		return err
	} else {
		// 已存在则更新奖金、奖池等可能变化的数据。
		draw.DrawDate = latest.DrawDate
		draw.RedNumbers = latest.RedNumbers
		draw.BlueNumber = latest.BlueNumber
		draw.SalesAmount = latest.SalesAmount
		draw.PoolAmount = latest.PoolAmount
		draw.PrizeJSON = latest.PrizeJSON
		if err := db.Save(&draw).Error; err != nil {
			return err
		}
	}

	return CheckDrawForTickets(draw)
}

func CheckDrawForTickets(draw Draw) error {
	var tickets []Ticket
	if err := db.Find(&tickets).Error; err != nil {
		return err
	}

	for _, t := range tickets {
		redHit, blueHit := MatchTicket(t, draw)
		level, amount := CalcPrize(redHit, blueHit)

		// 一等奖、二等奖为浮动奖金，从开奖接口读取。
		if level == "一等奖" || level == "二等奖" {
			amount = GetPrizeMoneyFromJSON(draw.PrizeJSON, level)
		}

		var result MatchResult
		err := db.Where("ticket_id = ? AND draw_id = ?", t.ID, draw.ID).First(&result).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			result = MatchResult{
				TicketID:    t.ID,
				DrawID:      draw.ID,
				RedHit:      redHit,
				BlueHit:     blueHit,
				PrizeLevel:  level,
				PrizeAmount: amount,
				CheckedAt:   time.Now(),
			}
			if err := db.Create(&result).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else {
			result.RedHit = redHit
			result.BlueHit = blueHit
			result.PrizeLevel = level
			result.PrizeAmount = amount
			result.CheckedAt = time.Now()
			if err := db.Save(&result).Error; err != nil {
				return err
			}
		}
	}

	return nil
}

// ParseTicketNumber 支持输入：01 05 09 12 22 31 + 08、01,05,09,12,22,31,08 等。
func ParseTicketNumber(raw string) ([]string, string, error) {
	raw = strings.ReplaceAll(raw, "，", ",")
	raw = strings.ReplaceAll(raw, "+", " ")
	raw = strings.ReplaceAll(raw, "|", " ")
	raw = strings.ReplaceAll(raw, ",", " ")
	raw = strings.ReplaceAll(raw, "、", " ")

	parts := strings.Fields(raw)
	if len(parts) != 7 {
		return nil, "", errors.New("必须是 6 个红球 + 1 个蓝球")
	}

	redSet := map[string]bool{}
	var reds []string

	for i := 0; i < 6; i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			return nil, "", errors.New("红球必须是数字")
		}
		if n < 1 || n > 33 {
			return nil, "", errors.New("红球范围必须是 01-33")
		}

		num := fmt.Sprintf("%02d", n)
		if redSet[num] {
			return nil, "", errors.New("红球不能重复")
		}

		redSet[num] = true
		reds = append(reds, num)
	}

	blueInt, err := strconv.Atoi(parts[6])
	if err != nil {
		return nil, "", errors.New("蓝球必须是数字")
	}
	if blueInt < 1 || blueInt > 16 {
		return nil, "", errors.New("蓝球范围必须是 01-16")
	}

	sort.Strings(reds)
	return reds, fmt.Sprintf("%02d", blueInt), nil
}

func MatchTicket(ticket Ticket, draw Draw) (int, bool) {
	ticketReds := strings.Split(ticket.RedNumbers, ",")
	drawReds := strings.Split(draw.RedNumbers, ",")

	drawRedSet := map[string]bool{}
	for _, r := range drawReds {
		drawRedSet[PadNumber(r)] = true
	}

	redHit := 0
	for _, r := range ticketReds {
		if drawRedSet[PadNumber(r)] {
			redHit++
		}
	}

	blueHit := PadNumber(ticket.BlueNumber) == PadNumber(draw.BlueNumber)
	return redHit, blueHit
}

func CalcPrize(redHit int, blueHit bool) (string, int64) {
	if redHit == 6 && blueHit {
		return "一等奖", 0
	}
	if redHit == 6 && !blueHit {
		return "二等奖", 0
	}
	if redHit == 5 && blueHit {
		return "三等奖", 3000
	}
	if redHit == 5 || (redHit == 4 && blueHit) {
		return "四等奖", 200
	}
	if redHit == 4 || (redHit == 3 && blueHit) {
		return "五等奖", 10
	}
	if blueHit {
		return "六等奖", 5
	}
	return "未中奖", 0
}

func GetPrizeMoneyFromJSON(prizeJSON string, level string) int64 {
	var list []PrizeGrade
	if err := json.Unmarshal([]byte(prizeJSON), &list); err != nil {
		return 0
	}

	levelMap := map[string]string{
		"一等奖": "1",
		"二等奖": "2",
		"三等奖": "3",
	}
	target := levelMap[level]

	for _, item := range list {
		t := strings.TrimSpace(fmt.Sprint(item.Type))
		if t == target || strings.Contains(t, level) {
			moneyText := fmt.Sprint(item.TypeMoney)
			moneyText = strings.ReplaceAll(moneyText, ",", "")
			moneyText = strings.TrimSpace(moneyText)

			money, _ := strconv.ParseInt(moneyText, 10, 64)
			return money
		}
	}

	return 0
}

func NormalizeNumberString(s string) string {
	s = strings.ReplaceAll(s, "，", ",")
	s = strings.ReplaceAll(s, " ", ",")
	s = strings.ReplaceAll(s, "、", ",")
	parts := strings.Split(s, ",")

	var nums []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		nums = append(nums, PadNumber(p))
	}

	sort.Strings(nums)
	return strings.Join(nums, ",")
}

func PadNumber(s string) string {
	s = strings.TrimSpace(s)
	n, err := strconv.Atoi(s)
	if err != nil {
		return s
	}
	return fmt.Sprintf("%02d", n)
}
