package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type response struct {
	Status    string     `json:"status"`
	Service   string     `json:"service"`
	Version   string     `json:"version,omitempty"`
	Timestamp *time.Time `json:"timestamp,omitempty"`
}

type product struct {
	ID          string  `json:"id,omitempty"`
	ProductID   int64   `json:"product_id,omitempty"`
	SKU         string  `json:"sku"`
	Name        string  `json:"name"`
	CategoryID  int64   `json:"category_id"`
	Price       float64 `json:"price"`
	Stock       float64 `json:"stock"`
	AverageCost float64 `json:"average_cost"`
	Active      bool    `json:"is_active"`
}

// Handler is the Vercel Go Function entrypoint for the toko API.
func Handler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")

	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	path := strings.TrimSuffix(r.URL.Path, "/")
	switch path {
	case "", "/", "/api", "/api/index":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET, OPTIONS")
			return
		}
		writeJSON(w, http.StatusOK, response{Status: "ok", Service: "backend_toko", Version: "v1"})
	case "/health", "/api/health", "/api/index/health":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET, OPTIONS")
			return
		}
		now := time.Now().UTC()
		writeJSON(w, http.StatusOK, response{Status: "ok", Service: "backend_toko", Timestamp: &now})
	case "/api/v1", "/api/index/v1":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET, OPTIONS")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"service": "backend_toko",
			"version": "v1",
			"endpoints": map[string]string{
				"health": "GET /api/v1/health", "products": "GET, POST /api/v1/products; DELETE /api/v1/products?id=... or ?sku=...",
			},
		})
	case "/api/v1/health", "/api/index/v1/health":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET, OPTIONS")
			return
		}
		now := time.Now().UTC()
		writeJSON(w, http.StatusOK, response{Status: "ok", Service: "backend_toko", Version: "v1", Timestamp: &now})
	case "/api/v1/me":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET, OPTIONS")
			return
		}
		user, ok := requireRole(w, r, "cashier", "packer", "manager")
		if ok {
			writeJSON(w, http.StatusOK, user)
		}
	case "/api/v1/products", "/api/index/v1/products":
		switch r.Method {
		case http.MethodGet:
			if _, ok := requireRole(w, r, "cashier", "packer", "manager"); !ok {
				return
			}
			listProducts(w, r)
		case http.MethodPost:
			if _, ok := requireRole(w, r, "cashier", "packer"); !ok {
				return
			}
			saveProduct(w, r)
		case http.MethodDelete:
			if _, ok := requireRole(w, r, "cashier", "packer"); !ok {
				return
			}
			deleteProduct(w, r)
		default:
			methodNotAllowed(w, "GET, POST, DELETE, OPTIONS")
		}
	case "/api/v1/receipts", "/api/index/v1/receipts":
		switch r.Method {
		case http.MethodGet:
			if _, ok := requireRole(w, r, "packer", "manager"); !ok {
				return
			}
			listReceipts(w, r)
		case http.MethodPost:
			user, ok := requireRole(w, r, "packer")
			if !ok {
				return
			}
			createReceipt(w, r, user)
		default:
			methodNotAllowed(w, "GET, POST, OPTIONS")
		}
	case "/api/v1/sales", "/api/index/v1/sales":
		switch r.Method {
		case http.MethodGet:
			if _, ok := requireRole(w, r, "cashier", "manager"); !ok {
				return
			}
			listSales(w, r)
		case http.MethodPost:
			user, ok := requireRole(w, r, "cashier")
			if !ok {
				return
			}
			createSale(w, r, user)
		default:
			methodNotAllowed(w, "GET, POST, OPTIONS")
		}
	case "/api/v1/stock-requests":
		switch r.Method {
		case http.MethodGet:
			user, ok := requireRole(w, r, "cashier", "packer", "manager")
			if !ok {
				return
			}
			listStockRequests(w, r, user)
		case http.MethodPost:
			user, ok := requireRole(w, r, "cashier")
			if !ok {
				return
			}
			createStockRequest(w, r, user)
		default:
			methodNotAllowed(w, "GET, POST, OPTIONS")
		}
	default:
		if strings.HasPrefix(path, "/api/v1/receipts/") {
			user, ok := requireRole(w, r, "packer")
			if !ok {
				return
			}
			if r.Method != http.MethodDelete {
				methodNotAllowed(w, "DELETE, OPTIONS")
				return
			}
			cancelReceipt(w, r, strings.TrimPrefix(path, "/api/v1/receipts/"), user)
			return
		}
		if strings.HasPrefix(path, "/api/v1/sales/") {
			user, ok := requireRole(w, r, "cashier")
			if !ok {
				return
			}
			if r.Method != http.MethodDelete {
				methodNotAllowed(w, "DELETE, OPTIONS")
				return
			}
			cancelSale(w, r, strings.TrimPrefix(path, "/api/v1/sales/"), user)
			return
		}
		if strings.HasPrefix(path, "/api/v1/stock-requests/") {
			parts := strings.Split(strings.TrimPrefix(path, "/api/v1/stock-requests/"), "/")
			if len(parts) != 2 || !validUUID(parts[0]) || r.Method != http.MethodPost {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "route not found"})
				return
			}
			switch parts[1] {
			case "submit":
				user, ok := requireRole(w, r, "packer")
				if ok {
					submitStockRequest(w, r, parts[0], user)
				}
			case "decision":
				user, ok := requireRole(w, r, "manager")
				if ok {
					decideStockRequest(w, r, parts[0], user)
				}
			case "receive":
				user, ok := requireRole(w, r, "packer")
				if ok {
					createReceiptForRequest(w, r, parts[0], user)
				}
			default:
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "route not found"})
			}
			return
		}
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "route not found"})
	}
}

func methodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
}

func supabaseRequest(r *http.Request, method, path string, payload []byte, prefer string) (*http.Response, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("SUPABASE_URL")), "/")
	key := strings.TrimSpace(os.Getenv("SUPABASE_SECRET_KEY"))
	if baseURL == "" || key == "" {
		return nil, errors.New("backend database is not configured")
	}
	req, err := http.NewRequestWithContext(r.Context(), method, baseURL+"/rest/v1/"+path, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("apikey", key)
	if !strings.HasPrefix(key, "sb_secret_") && !strings.HasPrefix(key, "sb_publishable_") {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	req.Header.Set("Content-Type", "application/json")
	if prefer != "" {
		req.Header.Set("Prefer", prefer)
	}
	return (&http.Client{Timeout: 15 * time.Second}).Do(req)
}

func listProducts(w http.ResponseWriter, r *http.Request) {
	resp, err := supabaseRequest(r, http.MethodGet,
		"products?is_active=eq.true&select=product_id,sku,name,category_id,price,stock,average_cost,is_active&order=product_id.asc", nil, "")
	if err != nil {
		backendError(w, err)
		return
	}
	defer resp.Body.Close()
	copyJSONResponse(w, resp)
}

func saveProduct(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	var input product
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid product JSON"})
		return
	}
	input.SKU = strings.TrimSpace(input.SKU)
	input.Name = strings.TrimSpace(input.Name)
	if input.SKU == "" || input.Name == "" || input.CategoryID < 1 ||
		!finiteNonnegative(input.Price) || !finiteNonnegative(input.Stock) || !finiteNonnegative(input.AverageCost) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sku, name, positive category_id, and nonnegative numeric price, stock, average_cost are required"})
		return
	}
	if math.Trunc(input.Stock) != input.Stock {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "stock must be a whole number"})
		return
	}
	id := input.ID
	if id == "" && input.ProductID != 0 {
		id = strconv.FormatInt(input.ProductID, 10)
	}
	// The Apps Script product form does not edit average_cost. Preserve the
	// current database value when it updates a product without sending an HPP.
	if id != "" && input.AverageCost == 0 {
		var current []product
		if err := fetchSupabaseJSON(r, "products?product_id=eq."+url.QueryEscape(id)+"&select=average_cost", &current); err != nil {
			backendError(w, err)
			return
		}
		if len(current) > 0 {
			input.AverageCost = current[0].AverageCost
		}
	}
	payload, _ := json.Marshal(map[string]any{
		"sku": input.SKU, "name": input.Name, "category_id": input.CategoryID,
		"price": input.Price, "stock": input.Stock, "average_cost": input.AverageCost,
	})
	path := "products?on_conflict=sku"
	method := http.MethodPost
	prefer := "resolution=merge-duplicates,return=representation"
	if id != "" {
		path = "products?product_id=eq." + url.QueryEscape(id)
		method = http.MethodPatch
		prefer = "return=representation"
	}
	resp, err := supabaseRequest(r, method, path, payload, prefer)
	if err != nil {
		backendError(w, err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		copyJSONResponse(w, resp)
		return
	}
	var rows []product
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rows); err != nil || len(rows) == 0 {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "database did not return the saved product"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]product{"product": rows[0]})
}

func deleteProduct(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	sku := strings.TrimSpace(r.URL.Query().Get("sku"))
	if id == "" && sku == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id or sku is required"})
		return
	}
	filter := "product_id=eq." + url.QueryEscape(id)
	if id == "" {
		filter = "sku=eq." + url.QueryEscape(sku)
	}
	resp, err := supabaseRequest(r, http.MethodPatch, "products?"+filter, []byte(`{"is_active":false}`), "return=minimal")
	if err != nil {
		backendError(w, err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		copyJSONResponse(w, resp)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func finiteNonnegative(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0
}

func backendError(w http.ResponseWriter, err error) {
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
}

func copyJSONResponse(w http.ResponseWriter, resp *http.Response) {
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
