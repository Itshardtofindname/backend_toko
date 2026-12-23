package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type receiptRequest struct {
	RequestID      string `json:"request_id"`
	StockRequestID string `json:"stock_request_id"`
	SupplierName   string `json:"supplier_name"`
	Items          []struct {
		SKU      string  `json:"sku"`
		Quantity int64   `json:"quantity"`
		UnitCost float64 `json:"unit_cost"`
	} `json:"items"`
}

type receiptItem struct {
	ReceiptItemID       string  `json:"receipt_item_id"`
	ReceiptID           string  `json:"receipt_id"`
	ProductID           int64   `json:"product_id"`
	SKU                 string  `json:"sku"`
	ProductName         string  `json:"product_name"`
	Quantity            int64   `json:"quantity"`
	UnitCost            float64 `json:"unit_cost"`
	LineTotal           float64 `json:"line_total"`
	StockBefore         int64   `json:"stock_before"`
	AverageCostBefore   float64 `json:"average_cost_before"`
	StockAfter          int64   `json:"stock_after"`
	AverageCostAfter    float64 `json:"average_cost_after"`
	InventoryValueAfter float64 `json:"inventory_value_after"`
}

type receiptRecord struct {
	ReceiptID    string        `json:"receipt_id"`
	ReceiptNo    string        `json:"receipt_no"`
	RequestID    *string       `json:"request_id"`
	BatchNo      *string       `json:"batch_no"`
	CreatedBy    *string       `json:"created_by"`
	SupplierName string        `json:"supplier_name"`
	ReceivedAt   string        `json:"received_at"`
	TotalAmount  float64       `json:"total_amount"`
	Status       string        `json:"status"`
	SyncStatus   string        `json:"sync_status"`
	SyncError    string        `json:"sync_error"`
	CancelledAt  *time.Time    `json:"cancelled_at"`
	Items        []receiptItem `json:"items"`
}

type saleRequest struct {
	RequestID      string  `json:"request_id"`
	DiscountType   string  `json:"discount_type"`
	DiscountInput  float64 `json:"discount_input"`
	TaxRate        float64 `json:"tax_rate"`
	PaymentMethod  string  `json:"payment_method"`
	AmountTendered float64 `json:"amount_tendered"`
	Items          []struct {
		SKU      string `json:"sku"`
		Quantity int64  `json:"quantity"`
	} `json:"items"`
}

type saleItem struct {
	SaleItemID        string  `json:"sale_item_id"`
	SaleID            string  `json:"sale_id"`
	ProductID         int64   `json:"product_id"`
	SKU               string  `json:"sku"`
	ProductName       string  `json:"product_name"`
	Quantity          int64   `json:"quantity"`
	UnitPrice         float64 `json:"unit_price"`
	UnitCost          float64 `json:"unit_cost"`
	LineSubtotal      float64 `json:"line_subtotal"`
	DiscountAllocated float64 `json:"discount_allocated"`
	TaxAllocated      float64 `json:"tax_allocated"`
	LineTotal         float64 `json:"line_total"`
	LineGrossProfit   float64 `json:"line_gross_profit"`
	StockBefore       int64   `json:"stock_before"`
	StockAfter        int64   `json:"stock_after"`
}

type saleRecord struct {
	SaleID         string     `json:"sale_id"`
	SaleNo         string     `json:"sale_no"`
	SoldAt         string     `json:"sold_at"`
	Subtotal       float64    `json:"subtotal"`
	DiscountType   string     `json:"discount_type"`
	DiscountInput  float64    `json:"discount_input"`
	DiscountAmount float64    `json:"discount_amount"`
	TaxRate        float64    `json:"tax_rate"`
	TaxAmount      float64    `json:"tax_amount"`
	TotalAmount    float64    `json:"total_amount"`
	PaymentMethod  string     `json:"payment_method"`
	AmountTendered float64    `json:"amount_tendered"`
	ChangeAmount   float64    `json:"change_amount"`
	GrossProfit    float64    `json:"gross_profit"`
	Status         string     `json:"status"`
	SyncStatus     string     `json:"sync_status"`
	SyncError      string     `json:"sync_error"`
	VoidedAt       *time.Time `json:"voided_at"`
	Items          []saleItem `json:"items"`
}

func fetchSupabaseJSON(r *http.Request, path string, target any) error {
	resp, err := supabaseRequest(r, http.MethodGet, path, nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return fmt.Errorf("supabase HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(target); err != nil {
		return fmt.Errorf("invalid Supabase response: %w", err)
	}
	return nil
}

func callSupabaseRPCArgs(r *http.Request, name string, args map[string]any) error {
	body, err := json.Marshal(args)
	if err != nil {
		return err
	}
	resp, err := supabaseRequest(r, http.MethodPost, "rpc/"+name, body, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		responseBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return fmt.Errorf("supabase RPC HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(responseBody)))
	}
	return nil
}

func getProducts(r *http.Request) ([]product, error) {
	var products []product
	err := fetchSupabaseJSON(r,
		"products?select=product_id,sku,name,category_id,price,stock,average_cost,is_active&order=product_id.asc", &products)
	return products, err
}

func listReceipts(w http.ResponseWriter, r *http.Request) {
	var rows []receiptRecord
	err := fetchSupabaseJSON(r,
		"stock_receipts?select=receipt_id,receipt_no,request_id,batch_no,created_by,supplier_name,received_at,total_amount,status,cancelled_at,items:stock_receipt_items(*)&order=received_at.desc&limit=100", &rows)
	if err != nil {
		backendError(w, err)
		return
	}
	for i := range rows {
		rows[i].SyncStatus = "SYNCED"
		rows[i].Items = normalizeReceiptItems(rows[i].Items, rows[i].ReceiptID)
	}
	writeJSON(w, http.StatusOK, rows)
}

func normalizeReceiptItems(items []receiptItem, receiptID string) []receiptItem {
	for i := range items {
		items[i].ReceiptID = receiptID
	}
	return items
}

func createReceipt(w http.ResponseWriter, r *http.Request, user storeUser) {
	var input receiptRequest
	if err := decodeJSON(r, &input); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid receipt JSON"})
		return
	}
	stockRequestID := strings.TrimSpace(input.StockRequestID)
	if !validUUID(stockRequestID) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "a receipt must fulfill an approved stock request"})
		return
	}
	createReceiptForRequestInput(w, r, stockRequestID, input, user)
}

func createReceiptForRequest(w http.ResponseWriter, r *http.Request, stockRequestID string, user storeUser) {
	var input receiptRequest
	if err := decodeJSON(r, &input); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid receipt JSON"})
		return
	}
	createReceiptForRequestInput(w, r, stockRequestID, input, user)
}

func createReceiptForRequestInput(w http.ResponseWriter, r *http.Request, stockRequestID string, input receiptRequest, user storeUser) {
	if len(input.Items) == 0 || len(input.Items) > 50 || len(input.SupplierName) > 120 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "receipt must contain 1–50 items; supplier name is limited to 120 characters"})
		return
	}
	receiptID := strings.TrimSpace(input.RequestID)
	if receiptID == "" || !validUUID(receiptID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "request_id must be a UUID"})
		return
	}
	var existing []receiptRecord
	existingPath := "stock_receipts?receipt_id=eq." + url.QueryEscape(receiptID) + "&select=receipt_id,receipt_no,request_id,batch_no,created_by,supplier_name,received_at,total_amount,status,cancelled_at,items:stock_receipt_items(*)"
	if err := fetchSupabaseJSON(r, existingPath, &existing); err != nil {
		backendError(w, err)
		return
	}
	if len(existing) > 0 {
		if existing[0].RequestID == nil || *existing[0].RequestID != stockRequestID {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "receipt ID already belongs to another request"})
			return
		}
		existing[0].SyncStatus = "SYNCED"
		existing[0].Items = normalizeReceiptItems(existing[0].Items, existing[0].ReceiptID)
		writeJSON(w, http.StatusOK, map[string]any{"message": "Penerimaan ini sudah tersimpan.", "receipt": existing[0]})
		return
	}
	products, err := getProducts(r)
	if err != nil {
		backendError(w, err)
		return
	}
	bySKU := map[string]product{}
	for _, p := range products {
		bySKU[strings.ToLower(strings.TrimSpace(p.SKU))] = p
	}
	seen := map[string]bool{}
	items := make([]receiptItem, 0, len(input.Items))
	snapshots := make([]map[string]any, 0, len(input.Items))
	total := 0.0
	for _, requested := range input.Items {
		sku := strings.TrimSpace(requested.SKU)
		key := strings.ToLower(sku)
		p, ok := bySKU[key]
		if sku == "" || seen[key] || !ok || !p.Active || requested.Quantity <= 0 || requested.UnitCost < 0 || !finiteNonnegative(requested.UnitCost) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "each receipt item requires a unique existing SKU, positive quantity, and nonnegative unit_cost"})
			return
		}
		seen[key] = true
		stockBefore := int64(p.Stock)
		stockAfter := stockBefore + requested.Quantity
		if stockAfter > math.MaxInt32 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "resulting stock exceeds supported range for " + sku})
			return
		}
		unitCost := roundTo(requested.UnitCost, 6)
		lineTotal := roundTo(float64(requested.Quantity)*unitCost, 2)
		averageAfter := roundTo((float64(stockBefore)*p.AverageCost+float64(requested.Quantity)*unitCost)/float64(stockAfter), 6)
		valueAfter := roundTo(float64(stockAfter)*averageAfter, 2)
		itemID, _ := newUUID()
		items = append(items, receiptItem{
			ReceiptItemID: itemID, ReceiptID: receiptID, ProductID: p.ProductID, SKU: p.SKU,
			ProductName: p.Name, Quantity: requested.Quantity, UnitCost: unitCost, LineTotal: lineTotal,
			StockBefore: stockBefore, AverageCostBefore: p.AverageCost, StockAfter: stockAfter,
			AverageCostAfter: averageAfter, InventoryValueAfter: valueAfter,
		})
		snapshots = append(snapshots, map[string]any{"product_id": p.ProductID, "sku": p.SKU, "stock": stockAfter, "average_cost": averageAfter})
		total += lineTotal
	}
	now := time.Now().UTC()
	receiptNo := "BRG-" + now.In(time.FixedZone("WIB", 7*60*60)).Format("20060102-150405") + "-" + strings.ToUpper(strings.ReplaceAll(receiptID, "-", "")[:8])
	batchNo := "BATCH-" + now.In(time.FixedZone("WIB", 7*60*60)).Format("20060102-150405") + "-" + strings.ToUpper(strings.ReplaceAll(receiptID, "-", "")[:8])
	record := receiptRecord{
		ReceiptID: receiptID, ReceiptNo: receiptNo, SupplierName: strings.TrimSpace(input.SupplierName),
		RequestID: &stockRequestID, BatchNo: &batchNo, CreatedBy: &user.ID,
		ReceivedAt: now.Format(time.RFC3339Nano), TotalAmount: roundTo(total, 2), Status: "POSTED",
		SyncStatus: "SYNCED", Items: items,
	}
	payload := map[string]any{
		"action": "POST", "receipt_id": receiptID, "receipt_no": receiptNo,
		"batch_no":      batchNo,
		"supplier_name": record.SupplierName, "received_at": record.ReceivedAt,
		"total_amount": record.TotalAmount, "items": items, "product_snapshots": snapshots,
	}
	if err := callSupabaseRPCArgs(r, "receive_stock_request", map[string]any{
		"p_request_id": stockRequestID, "p_actor_id": user.ID, "p_receipt": payload,
	}); err != nil {
		backendError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"message": "Barang masuk disimpan.", "receipt": record})
}

func cancelReceipt(w http.ResponseWriter, r *http.Request, receiptID string, user storeUser) {
	receiptID = strings.TrimSpace(receiptID)
	if !validUUID(receiptID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "receipt id must be a UUID"})
		return
	}
	var rows []receiptRecord
	path := "stock_receipts?receipt_id=eq." + url.QueryEscape(receiptID) + "&select=receipt_id,receipt_no,supplier_name,received_at,total_amount,status,cancelled_at,items:stock_receipt_items(*)"
	if err := fetchSupabaseJSON(r, path, &rows); err != nil {
		backendError(w, err)
		return
	}
	if len(rows) == 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "receipt not found"})
		return
	}
	receipt := rows[0]
	receipt.Items = normalizeReceiptItems(receipt.Items, receipt.ReceiptID)
	if receipt.Status == "CANCELLED" {
		receipt.SyncStatus = "SYNCED"
		writeJSON(w, http.StatusOK, map[string]any{"message": "Penerimaan sudah dibatalkan.", "receipt": receipt})
		return
	}
	if receipt.Status != "POSTED" && receipt.Status != "CANCELLED" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "only posted receipts can be cancelled"})
		return
	}
	products, err := getProducts(r)
	if err != nil {
		backendError(w, err)
		return
	}
	byID := map[string]product{}
	for _, p := range products {
		byID[strconv.FormatInt(p.ProductID, 10)] = p
	}
	snapshots := make([]map[string]any, 0, len(receipt.Items))
	for _, item := range receipt.Items {
		p, ok := byID[strconv.FormatInt(item.ProductID, 10)]
		if !ok {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "product " + item.SKU + " not found"})
			return
		}
		stock := int64(p.Stock) - item.Quantity
		if stock < 0 {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "insufficient stock to cancel receipt for " + item.SKU})
			return
		}
		averageCost := p.AverageCost
		if stock == 0 {
			averageCost = 0
		}
		snapshots = append(snapshots, map[string]any{"product_id": p.ProductID, "sku": p.SKU, "stock": stock, "average_cost": averageCost})
	}
	now := time.Now().UTC()
	receiptItems := make([]map[string]any, 0, len(receipt.Items))
	for _, item := range receipt.Items {
		receiptItems = append(receiptItems, map[string]any{"sku": item.SKU, "quantity": item.Quantity})
	}
	payload := map[string]any{
		"action": "CANCEL", "receipt_id": receiptID, "cancelled_at": now.Format(time.RFC3339Nano),
		"product_snapshots": snapshots, "receipt_items": receiptItems,
	}
	if err := callSupabaseRPCArgs(r, "cancel_stock_receipt_for_user", map[string]any{"p_payload": payload, "p_actor_id": user.ID}); err != nil {
		backendError(w, err)
		return
	}
	receipt.Status, receipt.SyncStatus, receipt.CancelledAt = "CANCELLED", "SYNCED", &now
	writeJSON(w, http.StatusOK, map[string]any{"message": "Penerimaan dibatalkan.", "receipt": receipt})
}

func listSales(w http.ResponseWriter, r *http.Request) {
	var rows []saleRecord
	if err := fetchSupabaseJSON(r, "sales?select=*,items:sale_items(*)&order=sold_at.desc&limit=100", &rows); err != nil {
		backendError(w, err)
		return
	}
	for i := range rows {
		rows[i].SyncStatus = "SYNCED"
		rows[i].Items = normalizeSaleItems(rows[i].Items, rows[i].SaleID)
	}
	writeJSON(w, http.StatusOK, rows)
}

func normalizeSaleItems(items []saleItem, saleID string) []saleItem {
	for i := range items {
		items[i].SaleID = saleID
	}
	return items
}

func createSale(w http.ResponseWriter, r *http.Request, user storeUser) {
	var input saleRequest
	if err := decodeJSON(r, &input); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid sale JSON"})
		return
	}
	if len(input.Items) == 0 || len(input.Items) > 50 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sale must contain 1–50 items"})
		return
	}
	discountType := strings.ToUpper(strings.TrimSpace(input.DiscountType))
	if discountType == "" {
		discountType = "AMOUNT"
	}
	paymentMethod := strings.ToUpper(strings.TrimSpace(input.PaymentMethod))
	if (discountType != "AMOUNT" && discountType != "PERCENT") || !finiteNonnegative(input.DiscountInput) ||
		!finiteNonnegative(input.TaxRate) || input.TaxRate > 100 || (paymentMethod != "CASH" && paymentMethod != "NON_CASH") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid discount, tax, or payment settings"})
		return
	}
	saleID := strings.TrimSpace(input.RequestID)
	if saleID == "" {
		var err error
		saleID, err = newUUID()
		if err != nil {
			backendError(w, err)
			return
		}
	}
	if !validUUID(saleID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "request_id must be a UUID"})
		return
	}
	var existing []saleRecord
	existingPath := "sales?sale_id=eq." + url.QueryEscape(saleID) + "&select=*,items:sale_items(*)"
	if err := fetchSupabaseJSON(r, existingPath, &existing); err != nil {
		backendError(w, err)
		return
	}
	if len(existing) > 0 {
		existing[0].SyncStatus = "SYNCED"
		existing[0].Items = normalizeSaleItems(existing[0].Items, existing[0].SaleID)
		writeJSON(w, http.StatusOK, map[string]any{"message": "Penjualan ini sudah tersimpan.", "sale": existing[0]})
		return
	}
	products, err := getProducts(r)
	if err != nil {
		backendError(w, err)
		return
	}
	bySKU := map[string]product{}
	for _, p := range products {
		bySKU[strings.ToLower(strings.TrimSpace(p.SKU))] = p
	}
	seen := map[string]bool{}
	type selected struct {
		p              product
		qty            int64
		subtotal, cogs float64
		stockAfter     int64
	}
	selectedItems := make([]selected, 0, len(input.Items))
	for _, req := range input.Items {
		key := strings.ToLower(strings.TrimSpace(req.SKU))
		p, ok := bySKU[key]
		if key == "" || seen[key] || !ok || !p.Active || req.Quantity <= 0 || req.Quantity > int64(p.Stock) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "each sale item must use a unique SKU with sufficient stock"})
			return
		}
		seen[key] = true
		unitPrice, unitCost := roundTo(p.Price, 2), p.AverageCost
		selectedItems = append(selectedItems, selected{p: p, qty: req.Quantity,
			subtotal: roundTo(float64(req.Quantity)*unitPrice, 2), cogs: roundTo(float64(req.Quantity)*unitCost, 2),
			stockAfter: int64(p.Stock) - req.Quantity})
	}
	subtotal := 0.0
	weights := make([]float64, len(selectedItems))
	for i, item := range selectedItems {
		subtotal += item.subtotal
		weights[i] = item.subtotal
	}
	subtotal = roundTo(subtotal, 2)
	discountInput, taxRate := roundTo(input.DiscountInput, 2), roundTo(input.TaxRate, 2)
	if (discountType == "PERCENT" && discountInput > 100) || (discountType == "AMOUNT" && discountInput > subtotal) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "discount exceeds allowed amount"})
		return
	}
	discount := discountInput
	if discountType == "PERCENT" {
		discount = roundTo(subtotal*discountInput/100, 2)
	}
	taxable := roundTo(subtotal-discount, 2)
	tax := roundTo(taxable*taxRate/100, 2)
	total := roundTo(taxable+tax, 2)
	tendered := total
	if paymentMethod == "CASH" {
		if !finiteNonnegative(input.AmountTendered) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "amount_tendered must be nonnegative"})
			return
		}
		tendered = roundTo(input.AmountTendered, 2)
		if tendered < total {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cash tendered is less than total"})
			return
		}
	}
	change := roundTo(tendered-total, 2)
	discountShares := allocateMoney(discount, weights)
	taxWeights := make([]float64, len(selectedItems))
	for i, item := range selectedItems {
		taxWeights[i] = roundTo(item.subtotal-discountShares[i], 2)
	}
	taxShares := allocateMoney(tax, taxWeights)
	items := make([]saleItem, 0, len(selectedItems))
	snapshots := make([]map[string]any, 0, len(selectedItems))
	profit := 0.0
	for i, item := range selectedItems {
		itemID, _ := newUUID()
		lineProfit := roundTo(taxWeights[i]-item.cogs, 2)
		items = append(items, saleItem{SaleItemID: itemID, SaleID: saleID, ProductID: item.p.ProductID, SKU: item.p.SKU,
			ProductName: item.p.Name, Quantity: item.qty, UnitPrice: roundTo(item.p.Price, 2), UnitCost: item.p.AverageCost,
			LineSubtotal: item.subtotal, DiscountAllocated: discountShares[i], TaxAllocated: taxShares[i],
			LineTotal: roundTo(taxWeights[i]+taxShares[i], 2), LineGrossProfit: lineProfit,
			StockBefore: int64(item.p.Stock), StockAfter: item.stockAfter})
		profit += lineProfit
		snapshots = append(snapshots, map[string]any{"product_id": item.p.ProductID, "sku": item.p.SKU, "stock": item.stockAfter, "average_cost": item.p.AverageCost})
	}
	now := time.Now().UTC()
	saleNo := "JUAL-" + now.In(time.FixedZone("WIB", 7*60*60)).Format("20060102-150405") + "-" + strings.ToUpper(strings.ReplaceAll(saleID, "-", "")[:8])
	record := saleRecord{SaleID: saleID, SaleNo: saleNo, SoldAt: now.Format(time.RFC3339Nano), Subtotal: subtotal,
		DiscountType: discountType, DiscountInput: discountInput, DiscountAmount: discount, TaxRate: taxRate, TaxAmount: tax,
		TotalAmount: total, PaymentMethod: paymentMethod, AmountTendered: tendered, ChangeAmount: change,
		GrossProfit: roundTo(profit, 2), Status: "POSTED", SyncStatus: "SYNCED", Items: items}
	payload := map[string]any{"action": "POST", "sale_id": saleID, "sale_no": saleNo, "sold_at": record.SoldAt,
		"subtotal": subtotal, "discount_type": discountType, "discount_input": discountInput, "discount_amount": discount,
		"tax_rate": taxRate, "tax_amount": tax, "total_amount": total, "payment_method": paymentMethod,
		"amount_tendered": tendered, "change_amount": change, "gross_profit": record.GrossProfit,
		"items": items, "product_snapshots": snapshots}
	if err := callSupabaseRPCArgs(r, "apply_sale_transaction_for_user", map[string]any{
		"p_payload": payload, "p_actor_id": user.ID,
	}); err != nil {
		backendError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"message": "Penjualan tersimpan.", "sale": record})
}

func cancelSale(w http.ResponseWriter, r *http.Request, saleID string, user storeUser) {
	saleID = strings.TrimSpace(saleID)
	if !validUUID(saleID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sale id must be a UUID"})
		return
	}
	var rows []saleRecord
	path := "sales?sale_id=eq." + url.QueryEscape(saleID) + "&select=*,items:sale_items(*)"
	if err := fetchSupabaseJSON(r, path, &rows); err != nil {
		backendError(w, err)
		return
	}
	if len(rows) == 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "sale not found"})
		return
	}
	sale := rows[0]
	sale.Items = normalizeSaleItems(sale.Items, sale.SaleID)
	if sale.Status == "VOID" {
		sale.SyncStatus = "SYNCED"
		writeJSON(w, http.StatusOK, map[string]any{"message": "Penjualan sudah dibatalkan.", "sale": sale})
		return
	}
	if sale.Status != "POSTED" && sale.Status != "VOID" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "only posted sales can be voided"})
		return
	}
	products, err := getProducts(r)
	if err != nil {
		backendError(w, err)
		return
	}
	byID := map[string]product{}
	for _, p := range products {
		byID[strconv.FormatInt(p.ProductID, 10)] = p
	}
	snapshots := make([]map[string]any, 0, len(sale.Items))
	for _, item := range sale.Items {
		p, ok := byID[strconv.FormatInt(item.ProductID, 10)]
		if !ok {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "product " + item.SKU + " not found"})
			return
		}
		stock := int64(p.Stock) + item.Quantity
		if stock > math.MaxInt32 {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "restored stock exceeds supported range for " + item.SKU})
			return
		}
		average := p.AverageCost
		if stock > 0 {
			average = roundTo((float64(int64(p.Stock))*p.AverageCost+float64(item.Quantity)*item.UnitCost)/float64(stock), 6)
		}
		snapshots = append(snapshots, map[string]any{"product_id": p.ProductID, "sku": p.SKU, "stock": stock, "average_cost": average})
	}
	now := time.Now().UTC()
	payload := map[string]any{"action": "VOID", "sale_id": saleID,
		"voided_at": now.Format(time.RFC3339Nano), "product_snapshots": snapshots}
	if err := callSupabaseRPCArgs(r, "apply_sale_transaction_for_user", map[string]any{"p_payload": payload, "p_actor_id": user.ID}); err != nil {
		backendError(w, err)
		return
	}
	sale.Status, sale.SyncStatus, sale.VoidedAt = "VOID", "SYNCED", &now
	writeJSON(w, http.StatusOK, map[string]any{"message": "Penjualan dibatalkan.", "sale": sale})
}

func decodeJSON(r *http.Request, target any) error {
	defer r.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

func roundTo(value float64, places int) float64 {
	factor := math.Pow10(places)
	return math.Round((value+math.Copysign(math.SmallestNonzeroFloat64, value))*factor) / factor
}

func allocateMoney(amount float64, weights []float64) []float64 {
	out := make([]float64, len(weights))
	total := 0.0
	for _, weight := range weights {
		total += weight
	}
	if len(weights) == 0 || amount == 0 || total <= 0 {
		return out
	}
	allocated := 0.0
	for i, weight := range weights {
		if i == len(weights)-1 {
			out[i] = roundTo(amount-allocated, 2)
			continue
		}
		part := math.Min(roundTo(amount*weight/total, 2), roundTo(amount-allocated, 2))
		out[i] = part
		allocated = roundTo(allocated+part, 2)
	}
	return out
}

func newUUID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	encoded := make([]byte, 36)
	hex.Encode(encoded[0:8], b[0:4])
	encoded[8] = '-'
	hex.Encode(encoded[9:13], b[4:6])
	encoded[13] = '-'
	hex.Encode(encoded[14:18], b[6:8])
	encoded[18] = '-'
	hex.Encode(encoded[19:23], b[8:10])
	encoded[23] = '-'
	hex.Encode(encoded[24:36], b[10:16])
	return string(encoded), nil
}

func validUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for i, c := range value {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
