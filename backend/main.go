package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const listenAddr = "127.0.0.1:3417"

var baseDir = detectBaseDir()

type OrderStatus string

const (
	StatusReserved OrderStatus = "reserved"
	StatusOutbound OrderStatus = "outbound"
	StatusReturned OrderStatus = "returned"
	StatusSettled  OrderStatus = "settled"
	StatusCanceled OrderStatus = "canceled"
)

type Equipment struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Stock          int     `json:"stock"`
	Available      int     `json:"available"`
	DailyRate      float64 `json:"dailyRate"`
	ReplacementFee float64 `json:"replacementFee"`
}

type EquipmentLine struct {
	EquipmentID string `json:"equipmentId"`
	Quantity    int    `json:"quantity"`
}

type ChargeLine struct {
	Label  string  `json:"label"`
	Amount float64 `json:"amount"`
}

type Event struct {
	At     string `json:"at"`
	Action string `json:"action"`
	Note   string `json:"note"`
}

type Order struct {
	ID             string          `json:"id"`
	ClientName     string          `json:"clientName"`
	EventName      string          `json:"eventName"`
	StartDate      string          `json:"startDate"`
	EndDate        string          `json:"endDate"`
	Status         OrderStatus     `json:"status"`
	Deposit        float64         `json:"deposit"`
	TransportFee   float64         `json:"transportFee"`
	SetupFee       float64         `json:"setupFee"`
	Discount       float64         `json:"discount"`
	Lines          []EquipmentLine `json:"lines"`
	Charges        []ChargeLine    `json:"charges"`
	DamageFee      float64         `json:"damageFee"`
	OverdueFee     float64         `json:"overdueFee"`
	RefundAmount   float64         `json:"refundAmount"`
	PayableAmount  float64         `json:"payableAmount"`
	CancelFee      float64         `json:"cancelFee"`
	SettlementNote string          `json:"settlementNote"`
	Events         []Event         `json:"events"`
	CreatedAt      string          `json:"createdAt"`
	UpdatedAt      string          `json:"updatedAt"`
}

type StoreData struct {
	NextID    int         `json:"nextId"`
	Inventory []Equipment `json:"inventory"`
	Orders    []Order     `json:"orders"`
}

type App struct {
	mu       sync.Mutex
	dataPath string
	data     StoreData
}

type CreateOrderRequest struct {
	ClientName        string          `json:"clientName"`
	EventName         string          `json:"eventName"`
	StartDate         string          `json:"startDate"`
	EndDate           string          `json:"endDate"`
	Deposit           float64         `json:"deposit"`
	TransportFee      float64         `json:"transportFee"`
	SetupFee          float64         `json:"setupFee"`
	Discount          float64         `json:"discount"`
	Lines             []EquipmentLine `json:"lines"`
	ConflictConfirmed bool            `json:"conflictConfirmed"`
}

type ConflictCheckRequest struct {
	StartDate string          `json:"startDate"`
	EndDate   string          `json:"endDate"`
	Lines     []EquipmentLine `json:"lines"`
}

type ConflictOrder struct {
	OrderID   string `json:"orderId"`
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
}

type EquipmentConflict struct {
	EquipmentID    string          `json:"equipmentId"`
	EquipmentName  string          `json:"equipmentName"`
	ConflictingQty int             `json:"conflictingQty"`
	ConflictOrders []ConflictOrder `json:"conflictOrders"`
}

type ConflictCheckResponse struct {
	HasConflicts bool                `json:"hasConflicts"`
	Conflicts    []EquipmentConflict `json:"conflicts"`
}

type ConflictError struct {
	Message   string              `json:"error"`
	Conflicts []EquipmentConflict `json:"conflicts"`
}

func (e *ConflictError) Error() string {
	return e.Message
}

type ReturnRequest struct {
	DamagedItems []EquipmentLine `json:"damagedItems"`
	ActualReturn string          `json:"actualReturn"`
	Note         string          `json:"note"`
}

type SettleRequest struct {
	Note string `json:"note"`
}

type CancelRequest struct {
	Reason string  `json:"reason"`
	Fee    float64 `json:"fee"`
}

type Dashboard struct {
	ActiveOrders int     `json:"activeOrders"`
	ToSettle     int     `json:"toSettle"`
	MonthlyDue   float64 `json:"monthlyDue"`
	DepositHeld  float64 `json:"depositHeld"`
}

type Overview struct {
	Inventory []Equipment `json:"inventory"`
	Orders    []Order     `json:"orders"`
	Dashboard Dashboard   `json:"dashboard"`
}

func main() {
	initLog()
	app, err := NewApp()
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/overview", app.handleOverview)
	mux.HandleFunc("/api/orders/check-conflicts", app.handleCheckConflicts)
	mux.HandleFunc("/api/orders", app.handleOrders)
	mux.HandleFunc("/api/orders/", app.handleOrderAction)
	mux.Handle("/", http.FileServer(http.Dir(filepath.Join(baseDir, "..", "frontend"))))
	log.Printf("stage-rent listening on http://%s", listenAddr)
	if err := http.ListenAndServe(listenAddr, mux); err != nil {
		_ = os.WriteFile("backend-fatal.log", []byte(err.Error()), 0644)
		log.Fatal(err)
	}
}

func initLog() {
	file, err := os.OpenFile(filepath.Join(baseDir, "backend.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	log.SetOutput(io.MultiWriter(file, os.Stderr))
}

func detectBaseDir() string {
	exePath, err := os.Executable()
	if err == nil {
		return filepath.Dir(exePath)
	}
	wd, err := os.Getwd()
	if err == nil {
		return wd
	}
	return "."
}

func NewApp() (*App, error) {
	path := filepath.Join(baseDir, "stage_rent_data.json")
	app := &App{dataPath: path}
	if err := app.load(); err != nil {
		return nil, err
	}
	return app, nil
}

func (a *App) load() error {
	bytes, err := os.ReadFile(a.dataPath)
	if errors.Is(err, os.ErrNotExist) {
		a.data = seedData()
		return a.saveLocked()
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(bytes, &a.data); err != nil {
		return err
	}
	if a.data.NextID == 0 {
		a.data.NextID = len(a.data.Orders) + 1
	}
	return nil
}

func (a *App) saveLocked() error {
	bytes, err := json.MarshalIndent(a.data, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(a.dataPath, bytes, 0644)
}

func seedData() StoreData {
	now := time.Now().Format(time.RFC3339)
	return StoreData{
		NextID: 3,
		Inventory: []Equipment{
			{ID: "truss-01", Name: "铝合金灯架套装", Stock: 18, Available: 16, DailyRate: 320, ReplacementFee: 1800},
			{ID: "beam-01", Name: "光束灯", Stock: 30, Available: 26, DailyRate: 180, ReplacementFee: 2600},
			{ID: "audio-01", Name: "线阵音响", Stock: 12, Available: 10, DailyRate: 450, ReplacementFee: 5200},
			{ID: "led-01", Name: "LED 屏模块", Stock: 60, Available: 52, DailyRate: 90, ReplacementFee: 900},
		},
		Orders: []Order{
			{
				ID: "SR-0001", ClientName: "青橙会展", EventName: "新品发布会", StartDate: todayPlus(1), EndDate: todayPlus(3),
				Status: StatusOutbound, Deposit: 6000, TransportFee: 800, SetupFee: 1500, Discount: 300,
				Lines:     []EquipmentLine{{EquipmentID: "truss-01", Quantity: 2}, {EquipmentID: "beam-01", Quantity: 4}},
				CreatedAt: now, UpdatedAt: now,
				Events: []Event{{At: now, Action: "创建订单", Note: "客户已支付押金"}, {At: now, Action: "确认出库", Note: "设备已锁定库存"}},
			},
			{
				ID: "SR-0002", ClientName: "南桥剧场", EventName: "小剧场巡演", StartDate: todayPlus(-4), EndDate: todayPlus(-2),
				Status: StatusReturned, Deposit: 9000, TransportFee: 1200, SetupFee: 2600, Discount: 0,
				Lines:     []EquipmentLine{{EquipmentID: "audio-01", Quantity: 2}, {EquipmentID: "led-01", Quantity: 8}},
				DamageFee: 900, OverdueFee: 0, CreatedAt: now, UpdatedAt: now,
				Events: []Event{{At: now, Action: "创建订单", Note: "巡演设备租赁"}, {At: now, Action: "确认出库", Note: "现场已签收"}, {At: now, Action: "归还登记", Note: "1 块 LED 屏模块破损"}},
			},
		},
	}
}

func todayPlus(days int) string {
	return time.Now().AddDate(0, 0, days).Format("2006-01-02")
}

func (a *App) handleOverview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "只支持 GET")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recalculateAllLocked()
	writeJSON(w, Overview{Inventory: a.data.Inventory, Orders: sortedOrders(a.data.Orders), Dashboard: a.dashboardLocked()})
}

func (a *App) handleOrders(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "只支持 POST")
		return
	}
	var req CreateOrderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式不正确")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	order, err := a.createOrderLocked(req)
	if err != nil {
		var conflictErr *ConflictError
		if errors.As(err, &conflictErr) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(conflictErr)
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, order)
}

func (a *App) handleCheckConflicts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "只支持 POST")
		return
	}
	var req ConflictCheckRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式不正确")
		return
	}
	if _, err := rentalDays(req.StartDate, req.EndDate); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.Lines) == 0 {
		writeJSON(w, ConflictCheckResponse{HasConflicts: false, Conflicts: nil})
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	result := a.checkConflictsLocked(req)
	writeJSON(w, result)
}

func (a *App) handleOrderAction(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/orders/"), "/")
	if len(parts) != 2 {
		writeError(w, http.StatusNotFound, "订单操作不存在")
		return
	}
	id, action := parts[0], parts[1]
	a.mu.Lock()
	defer a.mu.Unlock()
	index := a.findOrderIndexLocked(id)
	if index < 0 {
		writeError(w, http.StatusNotFound, "订单不存在")
		return
	}
	var err error
	switch action {
	case "outbound":
		err = a.outboundLocked(index)
	case "return":
		var req ReturnRequest
		if decodeErr := json.NewDecoder(r.Body).Decode(&req); decodeErr != nil {
			writeError(w, http.StatusBadRequest, "请求格式不正确")
			return
		}
		err = a.returnLocked(index, req)
	case "settle":
		var req SettleRequest
		if decodeErr := json.NewDecoder(r.Body).Decode(&req); decodeErr != nil {
			writeError(w, http.StatusBadRequest, "请求格式不正确")
			return
		}
		err = a.settleLocked(index, req)
	case "cancel":
		var req CancelRequest
		if decodeErr := json.NewDecoder(r.Body).Decode(&req); decodeErr != nil {
			writeError(w, http.StatusBadRequest, "请求格式不正确")
			return
		}
		err = a.cancelLocked(index, req)
	default:
		writeError(w, http.StatusNotFound, "订单操作不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, a.data.Orders[index])
}

func (a *App) checkConflictsLocked(req ConflictCheckRequest) ConflictCheckResponse {
	newStart, _ := time.Parse("2006-01-02", req.StartDate)
	newEnd, _ := time.Parse("2006-01-02", req.EndDate)

	conflictsMap := make(map[string]*EquipmentConflict)
	for _, line := range req.Lines {
		if line.Quantity <= 0 {
			continue
		}
		eq := a.findEquipmentLocked(line.EquipmentID)
		if eq == nil {
			continue
		}
		conflictsMap[line.EquipmentID] = &EquipmentConflict{
			EquipmentID:    eq.ID,
			EquipmentName:  eq.Name,
			ConflictingQty: 0,
			ConflictOrders: []ConflictOrder{},
		}
	}

	seenOrderEquip := make(map[string]map[string]bool)

	for _, order := range a.data.Orders {
		if order.Status != StatusReserved && order.Status != StatusOutbound {
			continue
		}
		existStart, err1 := time.Parse("2006-01-02", order.StartDate)
		existEnd, err2 := time.Parse("2006-01-02", order.EndDate)
		if err1 != nil || err2 != nil {
			continue
		}
		if newStart.After(existEnd) || newEnd.Before(existStart) {
			continue
		}
		for _, orderLine := range order.Lines {
			ec, ok := conflictsMap[orderLine.EquipmentID]
			if !ok {
				continue
			}
			if seenOrderEquip[orderLine.EquipmentID] == nil {
				seenOrderEquip[orderLine.EquipmentID] = make(map[string]bool)
			}
			if !seenOrderEquip[orderLine.EquipmentID][order.ID] {
				ec.ConflictOrders = append(ec.ConflictOrders, ConflictOrder{
					OrderID:   order.ID,
					StartDate: order.StartDate,
					EndDate:   order.EndDate,
				})
				seenOrderEquip[orderLine.EquipmentID][order.ID] = true
			}
			ec.ConflictingQty += orderLine.Quantity
		}
	}

	var conflicts []EquipmentConflict
	for _, ec := range conflictsMap {
		if len(ec.ConflictOrders) > 0 {
			conflicts = append(conflicts, *ec)
		}
	}

	sort.Slice(conflicts, func(i, j int) bool {
		return conflicts[i].EquipmentID < conflicts[j].EquipmentID
	})

	return ConflictCheckResponse{
		HasConflicts: len(conflicts) > 0,
		Conflicts:    conflicts,
	}
}

func (a *App) createOrderLocked(req CreateOrderRequest) (Order, error) {
	if strings.TrimSpace(req.ClientName) == "" || strings.TrimSpace(req.EventName) == "" {
		return Order{}, errors.New("客户和活动名称不能为空")
	}
	if _, err := rentalDays(req.StartDate, req.EndDate); err != nil {
		return Order{}, err
	}
	if len(req.Lines) == 0 {
		return Order{}, errors.New("至少选择一种设备")
	}
	if req.Deposit < 0 || req.TransportFee < 0 || req.SetupFee < 0 || req.Discount < 0 {
		return Order{}, errors.New("金额不能为负数")
	}
	for _, line := range req.Lines {
		if line.Quantity <= 0 {
			return Order{}, errors.New("设备数量必须大于 0")
		}
		eq := a.findEquipmentLocked(line.EquipmentID)
		if eq == nil {
			return Order{}, fmt.Errorf("设备 %s 不存在", line.EquipmentID)
		}
		if eq.Available < line.Quantity {
			return Order{}, fmt.Errorf("%s 可用库存不足", eq.Name)
		}
	}

	conflictResult := a.checkConflictsLocked(ConflictCheckRequest{
		StartDate: req.StartDate,
		EndDate:   req.EndDate,
		Lines:     req.Lines,
	})
	if conflictResult.HasConflicts && !req.ConflictConfirmed {
		return Order{}, &ConflictError{
			Message:   "存在设备时段冲突，请确认后再提交",
			Conflicts: conflictResult.Conflicts,
		}
	}

	now := time.Now().Format(time.RFC3339)
	events := []Event{{At: now, Action: "创建订单", Note: "订单待出库，库存尚未扣减"}}
	if conflictResult.HasConflicts && req.ConflictConfirmed {
		events = append(events, Event{At: now, Action: "创建订单", Note: "已确认设备时段冲突"})
	}
	order := Order{
		ID: fmt.Sprintf("SR-%04d", a.data.NextID), ClientName: strings.TrimSpace(req.ClientName), EventName: strings.TrimSpace(req.EventName),
		StartDate: req.StartDate, EndDate: req.EndDate, Status: StatusReserved, Deposit: round(req.Deposit), TransportFee: round(req.TransportFee),
		SetupFee: round(req.SetupFee), Discount: round(req.Discount), Lines: normalizeLines(req.Lines), CreatedAt: now, UpdatedAt: now,
		Events: events,
	}
	a.data.NextID++
	a.recalculateOrderLocked(&order)
	a.data.Orders = append(a.data.Orders, order)
	if err := a.saveLocked(); err != nil {
		return Order{}, err
	}
	return order, nil
}

func (a *App) outboundLocked(index int) error {
	order := &a.data.Orders[index]
	if order.Status != StatusReserved {
		return errors.New("只有待出库订单可以确认出库")
	}
	for _, line := range order.Lines {
		eq := a.findEquipmentLocked(line.EquipmentID)
		if eq == nil || eq.Available < line.Quantity {
			return errors.New("库存不足，不能出库")
		}
	}
	for _, line := range order.Lines {
		eq := a.findEquipmentLocked(line.EquipmentID)
		eq.Available -= line.Quantity
	}
	a.updateStatusLocked(order, StatusOutbound, "确认出库", "设备已锁定库存")
	return a.saveLocked()
}

func (a *App) returnLocked(index int, req ReturnRequest) error {
	order := &a.data.Orders[index]
	if order.Status != StatusOutbound {
		return errors.New("只有已出库订单可以登记归还")
	}
	damageFee := 0.0
	for _, damaged := range normalizeLines(req.DamagedItems) {
		if damaged.Quantity < 0 {
			return errors.New("损坏数量不能为负数")
		}
		orderedQty := lineQuantity(order.Lines, damaged.EquipmentID)
		if orderedQty == 0 || damaged.Quantity > orderedQty {
			return errors.New("损坏数量不能超过订单设备数量")
		}
		eq := a.findEquipmentLocked(damaged.EquipmentID)
		if eq == nil {
			return errors.New("损坏设备不存在")
		}
		damageFee += float64(damaged.Quantity) * eq.ReplacementFee
	}
	for _, line := range order.Lines {
		eq := a.findEquipmentLocked(line.EquipmentID)
		if eq != nil {
			eq.Available += line.Quantity
			if eq.Available > eq.Stock {
				eq.Available = eq.Stock
			}
		}
	}
	order.DamageFee = round(damageFee)
	order.OverdueFee = round(a.calculateOverdueLocked(order, req.ActualReturn))
	note := strings.TrimSpace(req.Note)
	if note == "" {
		note = "设备已归还，库存已恢复"
	}
	a.updateStatusLocked(order, StatusReturned, "归还登记", note)
	a.recalculateOrderLocked(order)
	return a.saveLocked()
}

func (a *App) settleLocked(index int, req SettleRequest) error {
	order := &a.data.Orders[index]
	if order.Status != StatusReturned {
		return errors.New("只有已归还订单可以结算")
	}
	order.SettlementNote = strings.TrimSpace(req.Note)
	a.recalculateOrderLocked(order)
	a.updateStatusLocked(order, StatusSettled, "完成结算", "已计算应收和押金退还")
	return a.saveLocked()
}

func (a *App) cancelLocked(index int, req CancelRequest) error {
	order := &a.data.Orders[index]
	if order.Status == StatusSettled || order.Status == StatusCanceled {
		return errors.New("已结算或已取消订单不能再次取消")
	}
	if req.Fee < 0 || req.Fee > order.Deposit {
		return errors.New("取消费不能为负，也不能超过押金")
	}
	if order.Status == StatusOutbound {
		for _, line := range order.Lines {
			eq := a.findEquipmentLocked(line.EquipmentID)
			if eq != nil {
				eq.Available += line.Quantity
				if eq.Available > eq.Stock {
					eq.Available = eq.Stock
				}
			}
		}
	}
	order.CancelFee = round(req.Fee)
	order.RefundAmount = round(order.Deposit - order.CancelFee)
	order.PayableAmount = order.CancelFee
	note := strings.TrimSpace(req.Reason)
	if note == "" {
		note = "客户取消，库存已回滚"
	}
	a.updateStatusLocked(order, StatusCanceled, "取消订单", note)
	return a.saveLocked()
}

func (a *App) recalculateAllLocked() {
	for i := range a.data.Orders {
		a.recalculateOrderLocked(&a.data.Orders[i])
	}
}

func (a *App) recalculateOrderLocked(order *Order) {
	days, err := rentalDays(order.StartDate, order.EndDate)
	if err != nil {
		days = 1
	}
	rent := 0.0
	for _, line := range order.Lines {
		eq := a.findEquipmentLocked(line.EquipmentID)
		if eq != nil {
			rent += eq.DailyRate * float64(line.Quantity) * float64(days)
		}
	}
	subtotal := rent + order.TransportFee + order.SetupFee + order.DamageFee + order.OverdueFee - order.Discount
	if subtotal < 0 {
		subtotal = 0
	}
	order.Charges = []ChargeLine{
		{Label: "设备租金", Amount: round(rent)},
		{Label: "运输费", Amount: round(order.TransportFee)},
		{Label: "搭建费", Amount: round(order.SetupFee)},
		{Label: "损耗扣款", Amount: round(order.DamageFee)},
		{Label: "逾期费", Amount: round(order.OverdueFee)},
		{Label: "优惠减免", Amount: -round(order.Discount)},
	}
	if order.Status == StatusCanceled {
		order.PayableAmount = order.CancelFee
		order.RefundAmount = round(order.Deposit - order.CancelFee)
		return
	}
	order.PayableAmount = round(subtotal)
	if order.Status == StatusSettled || order.Status == StatusReturned {
		order.RefundAmount = round(order.Deposit - order.PayableAmount)
		if order.RefundAmount < 0 {
			order.RefundAmount = 0
		}
	}
}

func (a *App) calculateOverdueLocked(order *Order, actualReturn string) float64 {
	if actualReturn == "" {
		actualReturn = time.Now().Format("2006-01-02")
	}
	end, err1 := time.Parse("2006-01-02", order.EndDate)
	actual, err2 := time.Parse("2006-01-02", actualReturn)
	if err1 != nil || err2 != nil || !actual.After(end) {
		return 0
	}
	days := int(actual.Sub(end).Hours() / 24)
	baseDaily := 0.0
	for _, line := range order.Lines {
		eq := a.findEquipmentLocked(line.EquipmentID)
		if eq != nil {
			baseDaily += eq.DailyRate * float64(line.Quantity)
		}
	}
	return baseDaily * float64(days) * 1.2
}

func (a *App) dashboardLocked() Dashboard {
	var d Dashboard
	for _, order := range a.data.Orders {
		switch order.Status {
		case StatusReserved, StatusOutbound:
			d.ActiveOrders++
			d.DepositHeld += order.Deposit
		case StatusReturned:
			d.ToSettle++
			d.MonthlyDue += order.PayableAmount
		case StatusSettled:
			d.MonthlyDue += order.PayableAmount
		}
	}
	d.MonthlyDue = round(d.MonthlyDue)
	d.DepositHeld = round(d.DepositHeld)
	return d
}

func (a *App) findEquipmentLocked(id string) *Equipment {
	for i := range a.data.Inventory {
		if a.data.Inventory[i].ID == id {
			return &a.data.Inventory[i]
		}
	}
	return nil
}

func (a *App) findOrderIndexLocked(id string) int {
	for i := range a.data.Orders {
		if a.data.Orders[i].ID == id {
			return i
		}
	}
	return -1
}

func (a *App) updateStatusLocked(order *Order, status OrderStatus, action, note string) {
	order.Status = status
	order.UpdatedAt = time.Now().Format(time.RFC3339)
	order.Events = append(order.Events, Event{At: order.UpdatedAt, Action: action, Note: note})
}

func rentalDays(startDate, endDate string) (int, error) {
	start, err := time.Parse("2006-01-02", startDate)
	if err != nil {
		return 0, errors.New("开始日期格式不正确")
	}
	end, err := time.Parse("2006-01-02", endDate)
	if err != nil {
		return 0, errors.New("结束日期格式不正确")
	}
	if end.Before(start) {
		return 0, errors.New("结束日期不能早于开始日期")
	}
	return int(end.Sub(start).Hours()/24) + 1, nil
}

func normalizeLines(lines []EquipmentLine) []EquipmentLine {
	merged := map[string]int{}
	for _, line := range lines {
		if line.Quantity > 0 {
			merged[line.EquipmentID] += line.Quantity
		}
	}
	out := make([]EquipmentLine, 0, len(merged))
	for id, qty := range merged {
		out = append(out, EquipmentLine{EquipmentID: id, Quantity: qty})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].EquipmentID < out[j].EquipmentID })
	return out
}

func lineQuantity(lines []EquipmentLine, id string) int {
	for _, line := range lines {
		if line.EquipmentID == id {
			return line.Quantity
		}
	}
	return 0
}

func sortedOrders(orders []Order) []Order {
	copied := append([]Order(nil), orders...)
	sort.Slice(copied, func(i, j int) bool { return copied[i].ID > copied[j].ID })
	return copied
}

func round(v float64) float64 {
	return math.Round(v*100) / 100
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

func parseAmount(value string) float64 {
	amount, _ := strconv.ParseFloat(value, 64)
	return amount
}

var _ = parseAmount
