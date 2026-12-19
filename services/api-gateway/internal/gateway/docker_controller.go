package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var (
	ErrProtectedService      = errors.New("protected service cannot be controlled from dashboard")
	ErrServiceNotFound       = errors.New("service not found in allowlist")
	ErrInvalidAction         = errors.New("action must be start, stop, or restart")
	ErrDockerControlDisabled = errors.New("docker lifecycle control is disabled")
	ErrContainerNotFound     = errors.New("docker container not found for service")
)

// ServiceDefinition describes a core TakmirAmanah microservice in the strict allowlist catalog.
type ServiceDefinition struct {
	ID                   string
	Name                 string
	Port                 int
	ComposeService       string
	WorkerComposeService string
	Controllable         bool
	ProtectedReason      string
}

// ServiceCatalog returns the ordered allowlist of all 6 core TakmirAmanah services.
func ServiceCatalog() []ServiceDefinition {
	return []ServiceDefinition{
		{
			ID:              "api-gateway",
			Name:            "API Gateway",
			Port:            2000,
			ComposeService:  "api-gateway",
			Controllable:    false,
			ProtectedReason: "Gateway utama tidak dapat dihentikan dari dashboard",
		},
		{
			ID:                   "tenant-iam-service",
			Name:                 "Tenant & IAM Service",
			Port:                 2001,
			ComposeService:       "tenant-iam-api",
			WorkerComposeService: "tenant-iam-worker",
			Controllable:         true,
		},
		{
			ID:                   "ledger-service",
			Name:                 "Ledger ISAK 35 Service",
			Port:                 2002,
			ComposeService:       "ledger-api",
			WorkerComposeService: "ledger-worker",
			Controllable:         true,
		},
		{
			ID:                   "donation-service",
			Name:                 "Donation & QRIS Service",
			Port:                 2003,
			ComposeService:       "donation-api",
			WorkerComposeService: "donation-worker",
			Controllable:         true,
		},
		{
			ID:                   "reporting-service",
			Name:                 "Reporting & Prayer Service",
			Port:                 2004,
			ComposeService:       "reporting-api",
			WorkerComposeService: "reporting-worker",
			Controllable:         true,
		},
		{
			ID:                   "audit-notif-service",
			Name:                 "Audit & Notification Service",
			Port:                 2005,
			ComposeService:       "audit-notif-api",
			WorkerComposeService: "audit-notif-worker",
			Controllable:         true,
		},
	}
}

func isProtectedInfraID(id string) bool {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "api-gateway", "postgres", "saas-postgres", "pgbouncer", "saas-pgbouncer", "redis", "nats", "traefik", "cloudflared":
		return true
	default:
		return false
	}
}

func lookupServiceDef(id string) (ServiceDefinition, bool) {
	normalized := strings.ToLower(strings.TrimSpace(id))
	for _, def := range ServiceCatalog() {
		if def.ID == normalized || def.ComposeService == normalized {
			return def, true
		}
	}
	return ServiceDefinition{}, false
}

// ContainerInfo holds live container metadata returned by Docker Engine API.
type ContainerInfo struct {
	ID             string
	Name           string
	ComposeService string
	State          string // running | exited | restarting | paused | created
	Status         string // e.g. "Up 2 hours (healthy)" or "Exited (0) 3 minutes ago"
}

// ControlActionResult summarizes the Docker containers affected by a lifecycle action.
type ControlActionResult struct {
	ServiceID          string   `json:"service_id"`
	Action             string   `json:"action"`
	AffectedContainers []string `json:"affected_containers"`
}

// ContainerController abstracts Docker Engine inspection & lifecycle operations for testability.
type ContainerController interface {
	IsEnabled() bool
	InspectServices(ctx context.Context) (map[string]ContainerInfo, bool)
	ControlService(ctx context.Context, serviceID, action string) (ControlActionResult, error)
}

// DockerController talks directly to Docker Engine API over Unix socket using Go's standard library.
type DockerController struct {
	enabled    bool
	baseURL    string
	httpClient *http.Client
}

// NewDockerController creates a Docker Engine client backed by a Unix domain socket (e.g. /var/run/docker.sock).
func NewDockerController(socketPath string, enabled bool) *DockerController {
	if strings.TrimSpace(socketPath) == "" {
		socketPath = "/var/run/docker.sock"
	}
	dialer := &net.Dialer{Timeout: 2 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socketPath)
		},
	}
	return &DockerController{
		enabled: enabled,
		baseURL: "http://docker",
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   15 * time.Second,
		},
	}
}

// NewDockerControllerWithClient creates a DockerController backed by a custom baseURL & http.Client (for tests).
func NewDockerControllerWithClient(baseURL string, client *http.Client, enabled bool) *DockerController {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	return &DockerController{
		enabled:    enabled,
		baseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		httpClient: client,
	}
}

func (c *DockerController) IsEnabled() bool {
	return c != nil && c.enabled
}

type dockerContainerJSON struct {
	ID     string            `json:"Id"`
	Names  []string          `json:"Names"`
	State  string            `json:"State"`
	Status string            `json:"Status"`
	Labels map[string]string `json:"Labels"`
}

func (c *DockerController) listContainers(ctx context.Context) ([]ContainerInfo, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, c.baseURL+"/containers/json?all=true", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("docker list containers http %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var raw []dockerContainerJSON
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&raw); err != nil {
		return nil, err
	}

	out := make([]ContainerInfo, 0, len(raw))
	for _, item := range raw {
		name := ""
		if len(item.Names) > 0 {
			name = strings.TrimPrefix(item.Names[0], "/")
		}
		out = append(out, ContainerInfo{
			ID:             item.ID,
			Name:           name,
			ComposeService: strings.TrimSpace(item.Labels["com.docker.compose.service"]),
			State:          strings.ToLower(strings.TrimSpace(item.State)),
			Status:         strings.TrimSpace(item.Status),
		})
	}
	return out, nil
}

// InspectServices resolves Docker container status for every service in ServiceCatalog.
// Returns (serviceID -> ContainerInfo, dockerConnected).
func (c *DockerController) InspectServices(ctx context.Context) (map[string]ContainerInfo, bool) {
	result := make(map[string]ContainerInfo)
	if c == nil {
		return result, false
	}
	containers, err := c.listContainers(ctx)
	if err != nil {
		return result, false
	}
	for _, def := range ServiceCatalog() {
		if info, ok := matchContainer(containers, def.ComposeService); ok {
			result[def.ID] = info
		}
	}
	return result, true
}

// ControlService executes start, stop, or restart on an allowlisted controllable service
// (and its paired worker container when present).
func (c *DockerController) ControlService(ctx context.Context, serviceID, action string) (ControlActionResult, error) {
	if !c.IsEnabled() {
		return ControlActionResult{}, ErrDockerControlDisabled
	}

	normID := strings.ToLower(strings.TrimSpace(serviceID))
	normAction := strings.ToLower(strings.TrimSpace(action))

	if isProtectedInfraID(normID) {
		return ControlActionResult{}, ErrProtectedService
	}
	def, ok := lookupServiceDef(normID)
	if !ok {
		return ControlActionResult{}, ErrServiceNotFound
	}
	if !def.Controllable {
		return ControlActionResult{}, ErrProtectedService
	}
	switch normAction {
	case "start", "stop", "restart":
	default:
		return ControlActionResult{}, ErrInvalidAction
	}

	containers, err := c.listContainers(ctx)
	if err != nil {
		return ControlActionResult{}, fmt.Errorf("connect docker engine: %w", err)
	}

	apiContainer, foundAPI := matchContainer(containers, def.ComposeService)
	if !foundAPI {
		return ControlActionResult{}, fmt.Errorf("%w: %s", ErrContainerNotFound, def.ComposeService)
	}

	targets := []ContainerInfo{apiContainer}
	if def.WorkerComposeService != "" {
		if workerContainer, foundWorker := matchContainer(containers, def.WorkerComposeService); foundWorker {
			targets = append(targets, workerContainer)
		}
	}

	affected := make([]string, 0, len(targets))
	for _, target := range targets {
		if err := c.execContainerAction(ctx, target.ID, normAction); err != nil {
			return ControlActionResult{}, fmt.Errorf("%s container %s: %w", normAction, target.Name, err)
		}
		affected = append(affected, target.Name)
	}

	return ControlActionResult{
		ServiceID:          def.ID,
		Action:             normAction,
		AffectedContainers: affected,
	}, nil
}

func (c *DockerController) execContainerAction(ctx context.Context, containerID, action string) error {
	var endpoint string
	switch action {
	case "start":
		endpoint = fmt.Sprintf("%s/containers/%s/start", c.baseURL, url.PathEscape(containerID))
	case "stop":
		endpoint = fmt.Sprintf("%s/containers/%s/stop?t=10", c.baseURL, url.PathEscape(containerID))
	case "restart":
		endpoint = fmt.Sprintf("%s/containers/%s/restart?t=10", c.baseURL, url.PathEscape(containerID))
	default:
		return ErrInvalidAction
	}

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, nil)
	if err != nil {
		return err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	// Docker Engine returns 204 No Content on success, or 304 Not Modified if already started/stopped.
	if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotModified || resp.StatusCode == http.StatusOK {
		return nil
	}
	return fmt.Errorf("docker engine returned HTTP %d", resp.StatusCode)
}

func matchContainer(containers []ContainerInfo, composeService string) (ContainerInfo, bool) {
	target := strings.ToLower(strings.TrimSpace(composeService))
	if target == "" {
		return ContainerInfo{}, false
	}
	// 1. Exact match on Docker Compose label `com.docker.compose.service`
	for _, c := range containers {
		if strings.ToLower(c.ComposeService) == target {
			return c, true
		}
	}
	// 2. Fallback: substring match on container name (e.g. masjid-financial-ledger-api-1)
	for _, c := range containers {
		if strings.Contains(strings.ToLower(c.Name), target) {
			return c, true
		}
	}
	return ContainerInfo{}, false
}
