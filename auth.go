package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

type storeUser struct {
	ID          string `json:"user_id"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	Active      bool   `json:"is_active"`
}

type authUserResponse struct {
	ID string `json:"id"`
}

func authenticateStoreUser(r *http.Request) (storeUser, error) {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(header) < 8 || !strings.EqualFold(header[:7], "Bearer ") {
		return storeUser{}, errors.New("missing bearer token")
	}
	token := strings.TrimSpace(header[7:])
	if token == "" {
		return storeUser{}, errors.New("missing bearer token")
	}

	baseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("SUPABASE_URL")), "/")
	apiKey := strings.TrimSpace(os.Getenv("SUPABASE_PUBLISHABLE_KEY"))
	if apiKey == "" {
		apiKey = strings.TrimSpace(os.Getenv("SUPABASE_ANON_KEY"))
	}
	if apiKey == "" {
		apiKey = strings.TrimSpace(os.Getenv("SUPABASE_SECRET_KEY"))
	}
	if baseURL == "" || apiKey == "" {
		return storeUser{}, errors.New("Supabase Auth is not configured")
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, baseURL+"/auth/v1/user", nil)
	if err != nil {
		return storeUser{}, err
	}
	req.Header.Set("apikey", apiKey)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if err != nil {
		return storeUser{}, fmt.Errorf("verify Supabase user: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return storeUser{}, errors.New("invalid or expired token")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return storeUser{}, fmt.Errorf("Supabase Auth returned HTTP %d", resp.StatusCode)
	}
	var authUser authUserResponse
	if err := json.NewDecoder(resp.Body).Decode(&authUser); err != nil || !validUUID(authUser.ID) {
		return storeUser{}, errors.New("invalid Supabase user response")
	}

	var profiles []storeUser
	path := "store_user_profiles?select=user_id,display_name,role,is_active&user_id=eq." + authUser.ID + "&limit=1"
	if err := fetchSupabaseJSON(r, path, &profiles); err != nil {
		return storeUser{}, fmt.Errorf("load store role: %w", err)
	}
	if len(profiles) == 0 || !profiles[0].Active {
		return storeUser{}, errors.New("store account is not active or has no assigned role")
	}
	user := profiles[0]
	if user.Role != "cashier" && user.Role != "packer" && user.Role != "manager" {
		return storeUser{}, errors.New("invalid store role")
	}
	return user, nil
}

func requireRole(w http.ResponseWriter, r *http.Request, roles ...string) (storeUser, bool) {
	user, err := authenticateStoreUser(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return storeUser{}, false
	}
	for _, role := range roles {
		if user.Role == role {
			return user, true
		}
	}
	writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
	return storeUser{}, false
}
