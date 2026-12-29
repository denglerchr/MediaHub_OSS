package syncer

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	repo "mediahub_oss/internal/repository"
)

// TestConnectionResult reports reachability, upload permissions, and schema
// compatibility of a sync target on Central.
type TestConnectionResult struct {
	Success            bool     `json:"success"`
	LatencyMs          int64    `json:"latency_ms"`
	RemoteDatabaseName string   `json:"remote_database_name"`
	RemoteVersion      string   `json:"remote_version"`
	CanCreate          bool     `json:"can_create"`
	Warnings           []string `json:"warnings"`
	Error              string   `json:"error"`
}

type remoteInfoResponse struct {
	Version string `json:"version"`
}

type remoteMeResponse struct {
	IsAdmin     bool `json:"is_admin"`
	Permissions []struct {
		DatabaseID string `json:"database_id"`
		CanCreate  bool   `json:"can_create"`
	} `json:"permissions"`
}

type remoteDatabaseResponse struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Config       repo.DatabaseConfig `json:"config"`
	CustomFields []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"custom_fields"`
	Error string `json:"error"`
}

// TestConnection queries GET {remote_url}/api/me, GET {remote_url}/api/database/{remote_database_id},
// and best-effort GET {remote_url}/api/info on Central to validate connectivity, can_create permissions,
// schema alignment, and major version compatibility.
func (w *Worker) TestConnection(ctx context.Context, localDB repo.Database, rule repo.DatabaseSync) (result TestConnectionResult, err error) {
	if err := w.hostPolicy.ValidateURL(rule.RemoteURL); err != nil {
		return TestConnectionResult{}, err
	}

	result.Warnings = []string{}
	started := time.Now()
	defer func() {
		result.LatencyMs = time.Since(started).Milliseconds()
	}()
	baseURL := strings.TrimRight(rule.RemoteURL, "/")

	// 1. Verify authentication & effective can_create permission via GET /api/me.
	meStatus, meBody, err := w.doCentralGet(ctx, baseURL+"/api/me", rule.APIKey)
	if err != nil {
		result.Error = fmt.Sprintf("failed to reach Central /api/me: %v", err)
		return result, nil
	}
	if meStatus != http.StatusOK {
		result.Error = fmt.Sprintf("Central /api/me rejected credentials with HTTP %d", meStatus)
		return result, nil
	}

	var me remoteMeResponse
	if err := json.Unmarshal(meBody, &me); err != nil {
		result.Error = fmt.Sprintf("invalid JSON from Central /api/me: %v", err)
		return result, nil
	}

	targetDBStr := rule.RemoteDatabaseID.String()
	for _, perm := range me.Permissions {
		if perm.DatabaseID == targetDBStr {
			result.CanCreate = perm.CanCreate
			break
		}
	}
	if me.IsAdmin && len(me.Permissions) == 0 {
		// Global admin session or admin API key with scope_admin; GET /api/me does not break out scope_create.
		result.CanCreate = true
		result.Warnings = append(result.Warnings,
			"Authenticated with a global admin identity (is_admin=true); prefer a dedicated Service Account key with explicit can_create + scope_create.")
	}

	// 2. Verify target database existence and schema compatibility.
	dbURL := fmt.Sprintf("%s/api/database/%s", baseURL, targetDBStr)
	dbStatus, dbBody, err := w.doCentralGet(ctx, dbURL, rule.APIKey)
	if err != nil {
		result.Error = fmt.Sprintf("failed to inspect target database on Central: %v", err)
		return result, nil
	}

	var remoteDB remoteDatabaseResponse
	jsonErr := json.Unmarshal(dbBody, &remoteDB)
	if dbStatus != http.StatusOK {
		msg := fmt.Sprintf("Central database inspection returned HTTP %d", dbStatus)
		if remoteDB.Error != "" {
			msg += ": " + remoteDB.Error
		}
		result.Error = msg
		return result, nil
	}
	if jsonErr != nil {
		result.Error = fmt.Sprintf("invalid JSON from Central database inspection: %v", jsonErr)
		return result, nil
	}

	result.RemoteDatabaseName = remoteDB.Name

	remoteFields := make(map[string]string, len(remoteDB.CustomFields))
	for _, cf := range remoteDB.CustomFields {
		remoteFields[cf.Name] = strings.ToUpper(cf.Type)
	}

	// Warn if any local custom field or static_fields tag is missing or type-mismatched on Central.
	for _, localCF := range localDB.CustomFields {
		remoteType, exists := remoteFields[localCF.Name]
		if !exists {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Local custom field %q does not exist on target database and uploads containing it will be rejected by Central (400 Bad Request).", localCF.Name))
			continue
		}
		if remoteType != localCF.Type.String() {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Local custom field %q has type %s while target database expects %s.", localCF.Name, localCF.Type.String(), remoteType))
		}
	}
	for k, val := range rule.StaticFields {
		remoteType, exists := remoteFields[k]
		if !exists {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Custom field %q from static_fields does not exist on target database and uploads containing it will be rejected by Central (400 Bad Request).", k))
			continue
		}
		if !isStaticValueCompatible(val, remoteType) {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Static field %q value (%T) may be incompatible with Central field type %s.", k, val, remoteType))
		}
	}

	for _, mt := range repo.AllMediaTypes() {
		if isMediaTypeExcludedByFilter(rule.Filter, mt) {
			continue
		}
		localAllowed := localDB.Config.IsAllowed(mt)
		remoteAllowed := remoteDB.Config.IsAllowed(mt)
		if localAllowed && !remoteAllowed {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Edge allows %s uploads, but Central has %s disallowed; synced %s files will be rejected by Central (415 Unsupported Media Type).", mt, mt, mt))
		}
		localConv := localDB.Config.AutoConversionFor(mt)
		remoteConv := remoteDB.Config.AutoConversionFor(mt)
		if localAllowed && remoteAllowed && localConv != "" && remoteConv != "" && !strings.EqualFold(localConv, remoteConv) {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Edge %s auto_conversion (%s) differs from Central (%s); Central may re-encode uploaded %s files.", mt, localConv, remoteConv, mt))
		}
	}

	// 3. Best-effort check of Central MediaHub major version via GET /api/info.
	if remoteVer, versionWarn := w.checkRemoteVersion(ctx, baseURL, rule.APIKey); remoteVer != "" {
		result.RemoteVersion = remoteVer
		if versionWarn != "" {
			result.Warnings = append(result.Warnings, versionWarn)
		}
	}

	if !result.CanCreate {
		result.Error = fmt.Sprintf("API key lacks effective can_create permission for target database %s.", targetDBStr)
		return result, nil
	}

	result.Success = true
	return result, nil
}

func evalMediaTypeCondition(cond repo.Condition, mt repo.MediaType) (permits, ok bool) {
	if cond.Field != "media_type" {
		return true, false
	}
	rhs, err := repo.ParseMediaTypeValue(cond.Value)
	if err != nil {
		return true, false
	}
	switch strings.TrimSpace(cond.Operator) {
	case "=":
		return rhs == mt, true
	case "!=":
		return rhs != mt, true
	default:
		return true, false
	}
}

// isMediaTypeExcludedByFilter returns true when a sync rule's filter statically guarantees
// that entries of media type mt will never be selected for upload.
func isMediaTypeExcludedByFilter(filter *repo.FilterGroup, mt repo.MediaType) bool {
	if filter == nil || (len(filter.Conditions) == 0 && len(filter.Groups) == 0) {
		return false
	}

	isOr := strings.ToLower(strings.TrimSpace(filter.Operator)) == "or"
	for _, cond := range filter.Conditions {
		permits, ok := evalMediaTypeCondition(cond, mt)
		if !isOr {
			if ok && !permits {
				return true
			}
		} else if !ok || permits {
			return false
		}
	}
	for i := range filter.Groups {
		excluded := isMediaTypeExcludedByFilter(&filter.Groups[i], mt)
		if !isOr {
			if excluded {
				return true
			}
		} else if !excluded {
			return false
		}
	}
	return isOr
}

func (w *Worker) checkRemoteVersion(ctx context.Context, baseURL, apiKey string) (string, string) {
	infoStatus, infoBody, err := w.doCentralGet(ctx, baseURL+"/api/info", apiKey)
	if err != nil || infoStatus != http.StatusOK {
		return "", ""
	}
	var info remoteInfoResponse
	if err := json.Unmarshal(infoBody, &info); err != nil {
		return "", ""
	}
	remoteVer := strings.TrimSpace(info.Version)
	if remoteVer == "" {
		return "", ""
	}

	localVer := strings.TrimSpace(w.localVersion)
	localMajor, localOK := parseMajorVersion(localVer)
	remoteMajor, remoteOK := parseMajorVersion(remoteVer)
	if localOK && remoteOK && localMajor != remoteMajor {
		return remoteVer, fmt.Sprintf("Target MediaHub major version (%s) differs from this instance (%s); API incompatibilities may occur.", remoteVer, localVer)
	}
	return remoteVer, ""
}

func parseMajorVersion(raw string) (int, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	if s == "" {
		return 0, false
	}
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0, false
	}
	v, err := strconv.Atoi(s[:end])
	if err != nil {
		return 0, false
	}
	return v, true
}

func isStaticValueCompatible(val any, remoteType string) bool {
	if val == nil {
		return true
	}
	switch strings.ToUpper(remoteType) {
	case "TEXT":
		_, ok := val.(string)
		return ok
	case "BOOLEAN":
		_, ok := val.(bool)
		return ok
	case "INTEGER":
		switch v := val.(type) {
		case int, int32, int64, uint64:
			return true
		case float64:
			return !math.IsNaN(v) && !math.IsInf(v, 0) && v == float64(int64(v))
		case json.Number:
			if _, err := v.Int64(); err == nil {
				return true
			}
			f, err := v.Float64()
			return err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f
		default:
			return false
		}
	case "REAL":
		switch v := val.(type) {
		case float64:
			return !math.IsNaN(v) && !math.IsInf(v, 0)
		case int, int32, int64, uint64:
			return true
		case json.Number:
			f, err := v.Float64()
			return err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
		default:
			return false
		}
	case "COORDINATE":
		_, err := repo.ParseCoordinate(val)
		return err == nil
	default:
		return true
	}
}

func (w *Worker) doCentralGet(ctx context.Context, targetURL, apiKey string) (int, []byte, error) {
	reqCtx := ctx
	if w.timeout > 0 {
		var cancel context.CancelFunc
		reqCtx, cancel = context.WithTimeout(ctx, w.timeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Accept", "application/json")

	resp, err := w.httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, body, nil
}
