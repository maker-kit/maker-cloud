// Command iot-server 是云的部署载体（薄壳）。
//
// 本质：它只做"组装"——加载配置，打开 PostgreSQL / MQTT / S3 三个具体实现，
// 构造 Cloud_Core，把 HTTP 管理面与 MCP 门面挂到同一个 listener 上，并订阅
// 云居中通配 topic。注册 / 绑定 / 授权 / 中转 / 预签名的全部业务规则都在
// cloud-sdk 里，server 自身不含任何业务分支（decisions D8 / spec-04 需求 1.5）。
//
// 依赖倒置的价值：换存储、换 broker、换对象存储只动这里的 open* 构造，
// Cloud_Core 与三个门面不改。
//
// TLS 不内嵌 dev/prod 分支：差异收敛在 broker 连接 URL（mqtt:// vs mqtts://）与
// S3 endpoint 配置（decisions D7）。启动时按 IOT_ENV 只做一次暴露面校验，
// 不把环境判断带进业务核。
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/iot-kit/sdk/cloud-sdk/binding"
	"github.com/iot-kit/sdk/cloud-sdk/channel"
	"github.com/iot-kit/sdk/cloud-sdk/core"
	httpfacade "github.com/iot-kit/sdk/cloud-sdk/facade/http"
	mcpfacade "github.com/iot-kit/sdk/cloud-sdk/facade/mcp"
	"github.com/iot-kit/sdk/cloud-sdk/identity"
	"github.com/iot-kit/sdk/cloud-sdk/objectstore/s3store"
	"github.com/xt-line/maker-kit/maker-cloud/services/iot/internal/admin"
	"github.com/xt-line/maker-kit/maker-cloud/services/iot/internal/admin/userclient"
	iotauth "github.com/xt-line/maker-kit/maker-cloud/services/iot/internal/auth"
	"github.com/xt-line/maker-kit/maker-cloud/services/iot/internal/browsertransport"
	"github.com/xt-line/maker-kit/maker-cloud/services/iot/internal/communityartifact"
	"github.com/xt-line/maker-kit/maker-cloud/services/iot/internal/deviceclaim"
	"github.com/xt-line/maker-kit/maker-cloud/services/iot/internal/photo"
)

func main() {
	if err := run(); err != nil {
		log.Fatalf("iot-server: %v", err)
	}
}

func run() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// —— 打开具体实现 ——
	repo, err := binding.OpenPostgres(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer repo.Close()

	ch, err := channel.NewMQTT(ctx, cfg.channelConfig())
	if err != nil {
		return err
	}
	defer ch.Close()

	objects, err := s3store.New(ctx, cfg.s3Config())
	if err != nil {
		return err
	}

	// —— 构造 Cloud_Core ——
	cloud, err := core.New(repo, ch, objects, core.Config{
		DefaultPresignTTL: cfg.PresignDefaultTTL,
		MaxPresignTTL:     cfg.PresignMaxTTL,
	})
	if err != nil {
		return err
	}
	photoRepo, err := photo.OpenPostgres(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer photoRepo.Close()
	photoService := photo.NewService(photoRepo, cloud, objects)
	boundCloud := photo.NewBindingAwareCloud(cloud, photoService)
	var communityArtifactHTTP http.Handler
	if cfg.CommunityArtifactToken != "" {
		communityArtifactHTTP, err = communityartifact.NewHandler(boundCloud, cfg.CommunityArtifactOwner, cfg.CommunityArtifactToken)
		if err != nil {
			return err
		}
	}

	var deviceHTTP, deviceMCP http.Handler
	var userVerifier deviceclaim.TokenVerifier
	if strings.TrimSpace(cfg.UserVerificationPublicKey) != "" {
		verifier, err := deviceclaim.NewEdDSAVerifier(cfg.UserVerificationPublicKey, time.Now)
		if err != nil {
			return err
		}
		userVerifier = verifier
	}
	var onboardingAdmin admin.OnboardingDirectory
	if cfg.DeviceOnboardingEnabled {
		deviceRepo, err := deviceclaim.OpenPostgres(ctx, cfg.DatabaseURL)
		if err != nil {
			return err
		}
		defer deviceRepo.Close()
		provisioner, err := deviceclaim.NewDynSecProvisioner(deviceclaim.DynSecConfig{
			URL: cfg.BrokerURL, AdminUsername: cfg.BrokerAdminUsername,
			AdminPassword: cfg.BrokerAdminPassword, CAFile: cfg.BrokerCAFile,
			RequireTLS: cfg.Env == "prod",
		})
		if err != nil {
			return err
		}
		deviceService, err := deviceclaim.NewService(deviceRepo, provisioner, boundCloud, userVerifier, deviceclaim.Config{
			BrokerEndpoint: cfg.PublicBrokerURL, ClaimTTL: cfg.DeviceClaimTTL,
			SessionTTL: cfg.DeviceSessionTTL, PresenceTTL: cfg.DevicePresenceTTL,
		})
		if err != nil {
			return err
		}
		deviceHTTP = deviceclaim.NewHTTPHandler(deviceService)
		deviceMCP = deviceclaim.NewMCPHandler(deviceService)
		if cfg.AdminEnabled {
			readDirectory, err := admin.OpenPostgresOnboardingDirectory(ctx, cfg.DatabaseURL, cfg.DevicePresenceTTL)
			if err != nil {
				return err
			}
			defer readDirectory.Close()
			onboardingAdmin = readDirectory
		}
	}

	// —— 订阅云居中通配 topic：回调把实际 topic + 原始字节交给 Cloud_Core ——
	// 来源身份只由实际命中的已认证 topic 推导，不信任 Frame 自报（spec-04 需求 5.4）。
	auditTracker := newRelayAuditTracker(time.Now)
	ingress := func(topic string, payload []byte) {
		audit, shouldAudit := auditTracker.parse(payload)
		if err := boundCloud.HandleMQTTIngress(context.Background(), topic, payload); err != nil {
			code := core.CodeOf(err)
			if code == "" {
				code = core.CodeUnavailable
			}
			if shouldAudit {
				log.Printf("iot-server: relay audit %s", audit.logLine("denied", string(code)))
			}
			// 只记非 payload 的拒绝类别与 topic 元数据（spec-04 需求 6.6）。
			log.Printf("iot-server: relay denied topic=%s code=%s", topic, code)
			return
		}
		if shouldAudit {
			log.Printf("iot-server: relay audit %s", audit.logLine("forwarded", "ok"))
			auditTracker.remember(audit)
		}
	}
	if err := ch.Subscribe(channel.AppSendTopicFilter, ingress); err != nil {
		return err
	}
	if err := ch.Subscribe(channel.UpTopicFilter, ingress); err != nil {
		return err
	}

	// —— HTTP 管理面与 MCP 门面复用同一 owner 接缝；/healthz 仅报告进程存活 ——
	auth := iotauth.NewOwnerAuthenticator(userVerifier)
	photoHTTP := photo.NewHTTPHandler(photoService, auth)
	var users admin.UserDirectory
	if cfg.AdminUserMCPURL != "" {
		users = userclient.NewMCPDirectory(cfg.AdminUserMCPURL)
	}
	var browserFrames http.Handler
	if cfg.BrowserWSEnabled {
		browserFrames = browsertransport.NewHandler(ctx, boundCloud, userVerifier, browsertransport.MQTTBroker{
			URL: cfg.BrokerURL, CAFile: cfg.BrokerCAFile, RequireTLS: cfg.Env == "prod",
		}, repo, cfg.BrowserOrigins)
	}
	mux := newPublicHandler(boundCloud, auth, cfg.MCPPath, cfg.AdminEnabled, users, onboardingAdmin, photoHTTP, deviceHTTP, deviceMCP, communityArtifactHTTP, browserFrames)

	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	// 优雅关停：收到信号后停止接受新连接。
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()

	log.Printf("iot-server: listening env=%s addr=%s mcp=%s broker=%s",
		cfg.Env, cfg.HTTPAddr, cfg.MCPPath, redactScheme(cfg.BrokerURL))
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// config 是 iot-server 的运行配置，全部来自环境变量 / 部署 secret。
type config struct {
	Env                       string
	HTTPAddr                  string
	MCPPath                   string
	DatabaseURL               string
	BrokerURL                 string
	BrokerUsername            string
	BrokerPasswordFile        string
	BrokerCAFile              string
	S3Endpoint                string
	S3Region                  string
	S3Bucket                  string
	S3PathStyle               bool
	S3AccessKeyID             string
	S3SecretAccessKey         string
	S3SessionToken            string
	PresignDefaultTTL         time.Duration
	PresignMaxTTL             time.Duration
	AdminEnabled              bool
	AdminUserMCPURL           string
	DeviceOnboardingEnabled   bool
	PublicBrokerURL           string
	BrokerAdminUsername       string
	BrokerAdminPassword       string
	UserVerificationPublicKey string
	DeviceClaimTTL            time.Duration
	DeviceSessionTTL          time.Duration
	DevicePresenceTTL         time.Duration
	CommunityArtifactOwner    string
	CommunityArtifactToken    string
	BrowserWSEnabled          bool
	BrowserOrigins            []string
}

// loadConfig 从环境变量读取配置并做 prod 暴露面校验。
// 秘密（DB DSN、broker 密码、S3 凭证）不打印到启动日志。
func loadConfig() (config, error) {
	c := config{
		Env:                       envOr("IOT_ENV", "dev"),
		HTTPAddr:                  envOr("IOT_HTTP_ADDR", "127.0.0.1:8080"),
		MCPPath:                   envOr("IOT_MCP_PATH", "/mcp"),
		DatabaseURL:               os.Getenv("IOT_DATABASE_URL"),
		BrokerURL:                 envOr("IOT_BROKER_URL", "mqtt://localhost:1883"),
		BrokerUsername:            os.Getenv("IOT_BROKER_USERNAME"),
		BrokerPasswordFile:        os.Getenv("IOT_BROKER_PASSWORD_FILE"),
		BrokerCAFile:              os.Getenv("IOT_BROKER_CA_FILE"),
		S3Endpoint:                os.Getenv("IOT_S3_ENDPOINT"),
		S3Region:                  envOr("IOT_S3_REGION", "us-east-1"),
		S3Bucket:                  os.Getenv("IOT_S3_BUCKET"),
		S3PathStyle:               envBool("IOT_S3_PATH_STYLE", false),
		S3AccessKeyID:             os.Getenv("AWS_ACCESS_KEY_ID"),
		S3SecretAccessKey:         os.Getenv("AWS_SECRET_ACCESS_KEY"),
		S3SessionToken:            os.Getenv("AWS_SESSION_TOKEN"),
		PresignDefaultTTL:         envDuration("IOT_PRESIGN_DEFAULT_TTL", core.DefaultPresignTTL),
		PresignMaxTTL:             envDuration("IOT_PRESIGN_MAX_TTL", core.MaxPresignTTL),
		AdminEnabled:              envBool("IOT_ADMIN_ENABLED", false),
		AdminUserMCPURL:           os.Getenv("IOT_ADMIN_USER_MCP_URL"),
		DeviceOnboardingEnabled:   envBool("IOT_DEVICE_ONBOARDING_ENABLED", false),
		PublicBrokerURL:           os.Getenv("IOT_PUBLIC_BROKER_URL"),
		BrokerAdminUsername:       os.Getenv("IOT_BROKER_ADMIN_USERNAME"),
		UserVerificationPublicKey: os.Getenv("IOT_USER_VERIFICATION_PUBLIC_KEY"),
		DeviceClaimTTL:            envDuration("IOT_DEVICE_CLAIM_TTL", 10*time.Minute),
		DeviceSessionTTL:          envDuration("IOT_DEVICE_SESSION_TTL", 24*time.Hour),
		DevicePresenceTTL:         envDuration("IOT_DEVICE_PRESENCE_TTL", 45*time.Second),
		CommunityArtifactOwner:    strings.TrimSpace(os.Getenv("IOT_COMMUNITY_ARTIFACT_OWNER_ID")),
		BrowserWSEnabled:          envBool("IOT_BROWSER_WS_ENABLED", false),
	}
	var originErr error
	c.BrowserOrigins, originErr = browsertransport.ParseOrigins(os.Getenv("IOT_BROWSER_ORIGINS"), c.Env == "prod")
	if originErr != nil {
		return config{}, originErr
	}
	if c.BrowserWSEnabled && strings.TrimSpace(c.UserVerificationPublicKey) == "" {
		return config{}, errors.New("IOT_BROWSER_WS_ENABLED requires the user verification public key")
	}
	communityTokenFile := strings.TrimSpace(os.Getenv("IOT_COMMUNITY_ARTIFACT_TOKEN_FILE"))
	if (communityTokenFile == "") != (c.CommunityArtifactOwner == "") {
		return config{}, errors.New("IOT community artifact owner and token file must be configured together")
	}
	if communityTokenFile != "" {
		token, err := readSecretFile("IOT_COMMUNITY_ARTIFACT_TOKEN_FILE")
		if err != nil {
			return config{}, err
		}
		c.CommunityArtifactToken = token
	}

	if strings.TrimSpace(c.DatabaseURL) == "" {
		return config{}, errors.New("IOT_DATABASE_URL is required")
	}
	if strings.TrimSpace(c.S3Bucket) == "" {
		return config{}, errors.New("IOT_S3_BUCKET is required")
	}
	if !validMCPPath(c.MCPPath) {
		return config{}, errors.New("IOT_MCP_PATH must be one clean absolute path outside reserved /healthz, /v1, and /admin routes")
	}
	if c.AdminEnabled && c.Env != "dev" {
		return config{}, errors.New("IOT_ADMIN_ENABLED is dev-only")
	}
	if c.AdminUserMCPURL != "" {
		if !c.AdminEnabled {
			return config{}, errors.New("IOT_ADMIN_USER_MCP_URL requires IOT_ADMIN_ENABLED")
		}
		parsed, err := url.Parse(c.AdminUserMCPURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return config{}, errors.New("IOT_ADMIN_USER_MCP_URL must be an absolute HTTP URL")
		}
	}
	if c.DeviceOnboardingEnabled {
		if c.Env != "dev" {
			return config{}, errors.New("IOT_DEVICE_ONBOARDING_ENABLED is dev-only until a trusted public bootstrap exists")
		}
		if strings.TrimSpace(c.PublicBrokerURL) == "" || strings.TrimSpace(c.BrokerAdminUsername) == "" || strings.TrimSpace(c.UserVerificationPublicKey) == "" {
			return config{}, errors.New("device onboarding requires public broker URL, broker admin username, and user verification key")
		}
		parsed, err := url.Parse(c.PublicBrokerURL)
		if err != nil || (parsed.Scheme != "mqtt" && parsed.Scheme != "mqtts") || parsed.Host == "" || parsed.User != nil {
			return config{}, errors.New("IOT_PUBLIC_BROKER_URL must be an absolute mqtt/mqtts URL without credentials")
		}
		password, err := readSecretFile("IOT_BROKER_ADMIN_PASSWORD_FILE")
		if err != nil {
			return config{}, err
		}
		c.BrokerAdminPassword = password
	}

	if c.BrokerPasswordFile != "" {
		raw, err := os.ReadFile(c.BrokerPasswordFile)
		if err != nil || strings.TrimSpace(string(raw)) == "" {
			return config{}, errors.New("IOT_BROKER_PASSWORD_FILE is unreadable or empty")
		}
	}

	// prod 暴露面校验：强制 mqtts，不内嵌到业务核（spec-04 需求 5.8 / design §10）。
	if c.Env == "prod" {
		if !strings.HasPrefix(c.BrokerURL, "mqtts://") {
			return config{}, errors.New("prod requires mqtts:// broker URL")
		}
	}
	return c, nil
}

func (c config) channelConfig() channel.MQTTConfig {
	return channel.MQTTConfig{
		URL:          c.BrokerURL,
		Username:     c.BrokerUsername,
		PasswordFile: c.BrokerPasswordFile,
		CAFile:       c.BrokerCAFile,
		RequireTLS:   c.Env == "prod",
	}
}

func newPublicHandler(service core.Service, auth identity.OwnerAuthenticator, mcpPath string, enableAdmin bool, users admin.UserDirectory, onboarding admin.OnboardingDirectory, photos, devices, deviceMCP, communityArtifacts http.Handler, browserFrames ...http.Handler) http.Handler {
	mux := http.NewServeMux()
	if enableAdmin {
		adminService := admin.NewService(service, users, onboarding)
		adminHTTP := admin.NewHTTPHandler(adminService)
		mux.Handle("/admin/mcp", admin.NewMCPHandler(adminService))
		mux.Handle("/admin", adminHTTP)
		mux.Handle("/admin/", adminHTTP)
	}
	if photos != nil {
		mux.Handle("POST /v1/cameras", photos)
		mux.Handle("GET /v1/cameras/{camera_id}", photos)
		mux.Handle("GET /v1/devices/{device_id}/cameras", photos)
		mux.Handle("POST /v1/photos/complete", photos)
		mux.Handle("GET /v1/photos/{capture_id}", photos)
	}
	if devices != nil {
		mux.Handle("POST /v1/device-registrations", devices)
		mux.Handle("POST /v1/device-claims", devices)
		mux.Handle("POST /v1/device-app-enrollments", devices)
		mux.Handle("POST /v1/device-list", devices)
		mux.Handle("POST /v1/device-sessions", devices)
		mux.Handle("POST /v1/device-presence", devices)
	}
	if deviceMCP != nil {
		mux.Handle("/devices/mcp", deviceMCP)
	}
	if communityArtifacts != nil {
		mux.Handle("POST /internal/v1/community-artifact-downloads", communityArtifacts)
	}
	if len(browserFrames) > 0 && browserFrames[0] != nil {
		mux.Handle("GET /v1/frames/ws", browserFrames[0])
	}
	mux.Handle("/", httpfacade.New(service, auth))
	mux.Handle(mcpPath, mcpfacade.New(service, auth))
	return mux
}

func validMCPPath(value string) bool {
	if value == "" || value == "/" || value == "/healthz" ||
		value == "/v1" || strings.HasPrefix(value, "/v1/") ||
		value == "/admin" || strings.HasPrefix(value, "/admin/") ||
		strings.HasSuffix(value, "/") {
		return false
	}
	if !strings.HasPrefix(value, "/") || path.Clean(value) != value {
		return false
	}
	return !strings.ContainsAny(value, "?#{} \t\r\n")
}

func (c config) s3Config() s3store.Config {
	return s3store.Config{
		Endpoint:        c.S3Endpoint,
		Region:          c.S3Region,
		Bucket:          c.S3Bucket,
		AccessKeyID:     c.S3AccessKeyID,
		SecretAccessKey: c.S3SecretAccessKey,
		SessionToken:    c.S3SessionToken,
		UsePathStyle:    c.S3PathStyle,
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	parsed, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return parsed
}

func envDuration(key string, def time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	parsed, err := time.ParseDuration(v)
	if err != nil {
		return def
	}
	return parsed
}

func readSecretFile(envKey string) (string, error) {
	path := strings.TrimSpace(os.Getenv(envKey))
	if path == "" {
		return "", errors.New(envKey + " is required")
	}
	raw, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(raw)) == "" {
		return "", errors.New(envKey + " is unreadable or empty")
	}
	return strings.TrimSpace(string(raw)), nil
}

// redactScheme 只保留 broker URL 的 scheme 用于日志，避免泄漏 host/凭证。
func redactScheme(brokerURL string) string {
	if idx := strings.Index(brokerURL, "://"); idx >= 0 {
		return brokerURL[:idx+3] + "…"
	}
	return "…"
}
