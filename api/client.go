package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

type ApiClient struct {
	HttpClient *http.Client
	Token      string
	ApiBaseUrl string
	Username   string
	Password   string
	Verbose    bool
}

// ClientOptions controls transport-level behavior for ApiClient.
type ClientOptions struct {
	InsecureSkipVerify bool
}

// tokenRefreshAttemptedKey marks a context that already retried a token refresh once.
// Prevents infinite refresh loops on repeated 401 responses.
type tokenRefreshAttemptedKey struct{}

func NewApiClient(baseURL string, token string, opts ...ClientOptions) *ApiClient {
	var cfg ClientOptions
	if len(opts) > 0 {
		cfg = opts[0]
	}

	transport := &http.Transport{
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 10,
		IdleConnTimeout:     90 * time.Second,
	}
	if cfg.InsecureSkipVerify {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}

	return &ApiClient{
		HttpClient: &http.Client{
			Timeout:   15 * time.Second,
			Transport: transport,
		},
		Token:      token,
		ApiBaseUrl: baseURL,
	}
}

func (client *ApiClient) request(ctx context.Context, method, apiPath string, body io.Reader) ([]byte, int, error) {
	if client.Verbose {
		fmt.Printf("%s %s\n", method, client.ApiBaseUrl+apiPath)
	}
	req, err := http.NewRequestWithContext(ctx, method, client.ApiBaseUrl+apiPath, body)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+client.Token)
	if method == http.MethodPost || method == http.MethodPut {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.HttpClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	// Record X-Total header (if present) for later diagnostics.
	// Try several header names used by Vikunja for the total-items count.
	totalStr := resp.Header.Get("X-Total")
	if totalStr == "" {
		totalStr = resp.Header.Get("Total")
	}
	if totalStr == "" {
		totalStr = resp.Header.Get("X-Total-Count")
	}
	if totalStr != "" {
		if total, err := strconv.Atoi(totalStr); err == nil {
			setLastTotal(total)
		}
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return respBody, resp.StatusCode, nil
}

func errorFromBody(status int, respBody []byte) error {
	// First try to decode the standard Vikunja JSON error payload
	var result map[string]string
	if err := json.Unmarshal(respBody, &result); err == nil {
		if msg, ok := result["message"]; ok {
			return fmt.Errorf("status code: %d, message: %s", status, msg)
		}
	}
	// Fallback: include at most the first 256 bytes of the raw body
	snippet := string(respBody)
	if len(snippet) > 256 {
		snippet = snippet[:256]
	}
	return fmt.Errorf("status code: %d, body: %s", status, snippet)
}

func (client *ApiClient) getCtx(ctx context.Context, apiPath string) (string, error) {
	respBody, status, err := client.request(ctx, http.MethodGet, apiPath, nil)
	if err != nil {
		return "", err
	}
	if status == http.StatusUnauthorized && ctx.Value(tokenRefreshAttemptedKey{}) == nil {
		// try to transparently refresh the token once
		if err := client.refreshToken(ctx); err == nil {
			// mark attempt to avoid infinite loops on repeated 401
			ctx = context.WithValue(ctx, tokenRefreshAttemptedKey{}, true)
			return client.getCtx(ctx, apiPath)
		}
	}
	if status < 200 || status >= 300 {
		return "", errorFromBody(status, respBody)
	}
	return string(respBody), nil
}

// putCtx sends a PUT request with context support.
func (client *ApiClient) putCtx(ctx context.Context, apiPath string, payload string) (string, error) {
	respBody, status, err := client.request(ctx, http.MethodPut, apiPath, bytes.NewBuffer([]byte(payload)))
	if err != nil {
		return "", err
	}
	if status == http.StatusUnauthorized && ctx.Value(tokenRefreshAttemptedKey{}) == nil {
		if err := client.refreshToken(ctx); err == nil {
			ctx = context.WithValue(ctx, tokenRefreshAttemptedKey{}, true)
			// retry once after refresh
			respBody, status, err = client.request(ctx, http.MethodPut, apiPath, bytes.NewBuffer([]byte(payload)))
			if err != nil {
				return "", err
			}
		}
	}
	if status < 200 || status >= 300 {
		return "", errorFromBody(status, respBody)
	}
	return string(respBody), nil
}

// deleteCtx sends a DELETE request with context support.
func (client *ApiClient) deleteCtx(ctx context.Context, apiPath string) (string, error) {
	respBody, status, err := client.request(ctx, http.MethodDelete, apiPath, nil)
	if err != nil {
		return "", err
	}
	if status == http.StatusUnauthorized && ctx.Value(tokenRefreshAttemptedKey{}) == nil {
		if err := client.refreshToken(ctx); err == nil {
			ctx = context.WithValue(ctx, tokenRefreshAttemptedKey{}, true)
			// retry once after refresh
			respBody, status, err = client.request(ctx, http.MethodDelete, apiPath, nil)
			if err != nil {
				return "", err
			}
		}
	}
	if status < 200 || status >= 300 {
		return "", errorFromBody(status, respBody)
	}
	return string(respBody), nil
}

func (client *ApiClient) postCtx(ctx context.Context, apiPath string, payload string) (string, error) {
	respBody, status, err := client.request(ctx, http.MethodPost, apiPath, bytes.NewBuffer([]byte(payload)))
	if err != nil {
		return "", err
	}
	// Avoid infinite recursion on /login: never try to refresh when the login endpoint itself returns 401.
	if status == http.StatusUnauthorized && apiPath != "/login" && ctx.Value(tokenRefreshAttemptedKey{}) == nil {
		if err := client.refreshToken(ctx); err == nil {
			ctx = context.WithValue(ctx, tokenRefreshAttemptedKey{}, true)
			// retry once after refresh
			respBody, status, err = client.request(ctx, http.MethodPost, apiPath, bytes.NewBuffer([]byte(payload)))
			if err != nil {
				return "", err
			}
		}
	}
	if status < 200 || status >= 300 {
		return "", errorFromBody(status, respBody)
	}
	return string(respBody), nil
}

func (client *ApiClient) Login(ctx context.Context, username string, password string, totp_passcode string) (string, error) {
	payload := map[string]string{
		"username":      username,
		"password":      password,
		"totp_passcode": totp_passcode,
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	response, err := client.postCtx(ctx, "/login", string(payloadBytes))
	if err != nil {
		return "", err
	}
	var result map[string]string
	err = json.Unmarshal([]byte(response), &result)
	if err != nil {
		return "", err
	}
	token, ok := result["token"]
	if !ok {
		// Print out the original json response as indented string
		formattedResponse, _ := json.MarshalIndent(result, "", "  ")
		fmt.Println(string(formattedResponse))
		return "", errors.New("token not found in response")
	}
	client.Token = token
	return token, nil
}

// GetAllUsers retrieves all existing users.
func (client *ApiClient) GetAllUsers(ctx context.Context) ([]User, error) {
	response, err := client.getCtx(ctx, "/users?include=details&s=")
	if err != nil {
		return nil, err
	}
	var users []User
	if client.Verbose {
		var prettyJSON bytes.Buffer
		err = json.Indent(&prettyJSON, []byte(response), "", "  ")
		if err == nil {
			fmt.Println("Raw JSON response:", prettyJSON.String())
		}
	}
	err = json.Unmarshal([]byte(response), &users)
	if err != nil {
		return nil, err
	}
	return users, nil
}

func (client *ApiClient) GetAllProjects(ctx context.Context) ([]Project, error) {
	response, err := client.getCtx(ctx, "/projects")
	if err != nil {
		return nil, err
	}
	var projects []Project
	if client.Verbose {
		var prettyJSON bytes.Buffer
		err = json.Indent(&prettyJSON, []byte(response), "", "  ")
		if err == nil {
			fmt.Println("Raw JSON response:", prettyJSON.String())
		}
	}
	err = json.Unmarshal([]byte(response), &projects)
	if err != nil {
		return nil, err
	}
	return projects, nil
}

// GetProjectUsers retrieves all users that a given project is shared with.
func (client *ApiClient) GetProjectUsers(ctx context.Context, projectID int) ([]UserWithRight, error) {
	apiEndpoint := fmt.Sprintf("/projects/%d/users", projectID)

	response, err := client.getCtx(ctx, apiEndpoint)
	if err != nil {
		return nil, err
	}

	var usersWithRights []UserWithRight
	err = json.Unmarshal([]byte(response), &usersWithRights)
	if err != nil {
		return nil, err
	}

	return usersWithRights, nil
}

// GetProject retrieves a single project by its ID.
type projectCreate struct {
	Title           string `json:"title"`
	Description     string `json:"description,omitempty"`
	ParentProjectID int    `json:"parent_project_id,omitempty"`
}

func (client *ApiClient) CreateProject(ctx context.Context, p Project) (Project, error) {
	payload, _ := json.Marshal(projectCreate{
		Title:           p.Title,
		Description:     p.Description,
		ParentProjectID: p.ParentProjectID,
	})
	resp, err := client.putCtx(ctx, "/projects", string(payload))
	if err != nil {
		return Project{}, err
	}
	var created Project
	if err := json.Unmarshal([]byte(resp), &created); err != nil {
		return Project{}, err
	}
	return created, nil
}

func (client *ApiClient) DeleteProject(ctx context.Context, id int) (string, error) {
	return client.deleteCtx(ctx, "/projects/"+strconv.Itoa(id))
}

func (client *ApiClient) GetProject(ctx context.Context, projectID int) (Project, error) {
	apiEndpoint := fmt.Sprintf("/projects/%d", projectID)

	response, err := client.getCtx(ctx, apiEndpoint)
	if err != nil {
		return Project{}, err
	}

	var project Project
	err = json.Unmarshal([]byte(response), &project)
	if err != nil {
		return Project{}, err
	}

	return project, nil
}

// ---------------------------------------------------------------------
// Credential helper & token refresh
// ---------------------------------------------------------------------

// SetCredentials stores fallback username/password for automatic re-login.
func (client *ApiClient) SetCredentials(username, password string) {
	client.Username = username
	client.Password = password
}

// refreshToken tries to obtain a new JWT using the stored credentials.
func (client *ApiClient) refreshToken(ctx context.Context) error {
	if client.Username == "" || client.Password == "" {
		return fmt.Errorf("missing stored credentials")
	}
	_, err := client.Login(ctx, client.Username, client.Password, "")
	return err
}
