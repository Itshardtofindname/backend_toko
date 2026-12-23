package main

import (
	"net/http"
	"net/url"
	"strings"
	"time"
)

type stockRequestInput struct {
	RequestID string `json:"request_id"`
	Items     []struct {
		SKU      string `json:"sku"`
		Quantity int64  `json:"quantity"`
	} `json:"items"`
}

type stockRequestItemRecord struct {
	RequestItemID     string `json:"request_item_id"`
	RequestID         string `json:"request_id"`
	ProductID         int64  `json:"product_id"`
	SKU               string `json:"sku"`
	ProductName       string `json:"product_name"`
	RequestedQuantity int64  `json:"requested_quantity"`
	ApprovedQuantity  *int64 `json:"approved_quantity"`
	ReceivedQuantity  int64  `json:"received_quantity"`
}

type stockRequestRecord struct {
	RequestID    string                   `json:"request_id"`
	RequestNo    string                   `json:"request_no"`
	Status       string                   `json:"status"`
	CashierID    string                   `json:"cashier_id"`
	PackerID     *string                  `json:"packer_id"`
	SubmittedAt  *time.Time               `json:"submitted_at"`
	DecidedBy    *string                  `json:"decided_by"`
	DecidedAt    *time.Time               `json:"decided_at"`
	DecisionNote *string                  `json:"decision_note"`
	CreatedAt    time.Time                `json:"created_at"`
	UpdatedAt    time.Time                `json:"updated_at"`
	Items        []stockRequestItemRecord `json:"items"`
}

func listStockRequests(w http.ResponseWriter, r *http.Request, user storeUser) {
	path := "stock_requests?select=request_id,request_no,status,cashier_id,packer_id,submitted_at,decided_by,decided_at,decision_note,created_at,updated_at,items:stock_request_items(*)&order=created_at.desc&limit=100"
	if user.Role == "cashier" {
		path += "&cashier_id=eq." + url.QueryEscape(user.ID)
	}
	var rows []stockRequestRecord
	if err := fetchSupabaseJSON(r, path, &rows); err != nil {
		backendError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rows)
}

func createStockRequest(w http.ResponseWriter, r *http.Request, user storeUser) {
	var input stockRequestInput
	if err := decodeJSON(r, &input); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid stock request JSON"})
		return
	}
	if len(input.Items) == 0 || len(input.Items) > 50 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "stock request must contain 1–50 items"})
		return
	}
	requestID := strings.TrimSpace(input.RequestID)
	if requestID == "" {
		var err error
		requestID, err = newUUID()
		if err != nil {
			backendError(w, err)
			return
		}
	}
	if !validUUID(requestID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "request_id must be a UUID"})
		return
	}
	products, err := getProducts(r)
	if err != nil {
		backendError(w, err)
		return
	}
	bySKU := make(map[string]product, len(products))
	for _, p := range products {
		bySKU[strings.ToLower(strings.TrimSpace(p.SKU))] = p
	}
	seen := make(map[string]bool, len(input.Items))
	items := make([]map[string]any, 0, len(input.Items))
	for _, requested := range input.Items {
		sku := strings.TrimSpace(requested.SKU)
		key := strings.ToLower(sku)
		p, exists := bySKU[key]
		if sku == "" || seen[key] || !exists || !p.Active || requested.Quantity < 1 || requested.Quantity > 2147483647 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "each request item requires a unique active SKU and positive quantity"})
			return
		}
		seen[key] = true
		itemID, err := newUUID()
		if err != nil {
			backendError(w, err)
			return
		}
		items = append(items, map[string]any{
			"request_item_id": itemID, "product_id": p.ProductID, "sku": p.SKU,
			"product_name": p.Name, "requested_quantity": requested.Quantity,
		})
	}
	now := time.Now().In(time.FixedZone("WIB", 7*60*60))
	requestNo := "REQ-" + now.Format("20060102-150405") + "-" + strings.ToUpper(strings.ReplaceAll(requestID, "-", "")[:8])
	if err := callSupabaseRPCArgs(r, "create_stock_request", map[string]any{
		"p_request_id": requestID, "p_request_no": requestNo, "p_actor_id": user.ID, "p_items": items,
	}); err != nil {
		backendError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"message": "Permintaan stok dibuat.", "request_id": requestID, "request_no": requestNo, "status": "REQUESTED"})
}

func submitStockRequest(w http.ResponseWriter, r *http.Request, requestID string, user storeUser) {
	if err := callSupabaseRPCArgs(r, "submit_stock_request", map[string]any{
		"p_request_id": requestID, "p_actor_id": user.ID,
	}); err != nil {
		backendError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"request_id": requestID, "status": "PENDING_APPROVAL"})
}

func decideStockRequest(w http.ResponseWriter, r *http.Request, requestID string, user storeUser) {
	var input struct {
		Decision string `json:"decision"`
		Note     string `json:"note"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid decision JSON"})
		return
	}
	decision := strings.ToUpper(strings.TrimSpace(input.Decision))
	if (decision != "APPROVE" && decision != "REJECT") || len(input.Note) > 500 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "decision must be APPROVE or REJECT and note is limited to 500 characters"})
		return
	}
	approved := decision == "APPROVE"
	if err := callSupabaseRPCArgs(r, "decide_stock_request", map[string]any{
		"p_request_id": requestID, "p_actor_id": user.ID, "p_approved": approved, "p_note": input.Note,
	}); err != nil {
		backendError(w, err)
		return
	}
	status := "REJECTED"
	if approved {
		status = "APPROVED"
	}
	writeJSON(w, http.StatusOK, map[string]any{"request_id": requestID, "status": status})
}
