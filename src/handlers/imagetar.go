package handlers

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/partial"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/types"
	"egithubapi/config"
	"egithubapi/utils"
)

// DebounceEntry 防抖条目
type DebounceEntry struct {
	LastRequest time.Time
	UserID      string
}

// DownloadDebouncer 下载防抖器
type DownloadDebouncer struct {
	mu          sync.RWMutex
	entries     map[string]*DebounceEntry
	window      time.Duration
	lastCleanup time.Time
}

// NewDownloadDebouncer 创建下载防抖器
func NewDownloadDebouncer(window time.Duration) *DownloadDebouncer {
	return &DownloadDebouncer{
		entries:     make(map[string]*DebounceEntry),
		window:      window,
		lastCleanup: time.Now(),
	}
}

// ShouldAllow 检查是否应该允许请求
func (d *DownloadDebouncer) ShouldAllow(userID, contentKey string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	key := userID + ":" + contentKey
	now := time.Now()

	if entry, exists := d.entries[key]; exists {
		if now.Sub(entry.LastRequest) < d.window {
			return false
		}
	}

	d.entries[key] = &DebounceEntry{
		LastRequest: now,
		UserID:      userID,
	}

	if time.Since(d.lastCleanup) > 5*time.Minute {
		d.cleanup(now)
		d.lastCleanup = now
	}

	return true
}

// cleanup 清理过期条目
func (d *DownloadDebouncer) cleanup(now time.Time) {
	for key, entry := range d.entries {
		if now.Sub(entry.LastRequest) > d.window*2 {
			delete(d.entries, key)
		}
	}
}

// generateContentFingerprint 生成内容指纹
func generateContentFingerprint(images []string, platform string) string {
	sortedImages := make([]string, len(images))
	copy(sortedImages, images)
	sort.Strings(sortedImages)

	content := strings.Join(sortedImages, "|") + ":" + platform

	hash := md5.Sum([]byte(content))
	return hex.EncodeToString(hash[:])
}

// getUserID 获取用户标识
func getUserID(c *gin.Context) string {
	// 不要信任客户端 cookie 作为身份：本服务不签发 "session_id"，
	// 它完全由客户端控制。旧实现优先读取该 cookie，攻击者每次换一个值
	// 就能获得新的防抖条目，5s/60s 的下载防抖形同虚设。
	// 统一使用 IP + User-Agent 的哈希作为稳定的用户标识。
	ip := c.ClientIP()
	userAgent := c.GetHeader("User-Agent")
	if userAgent == "" {
		userAgent = "unknown"
	}

	combined := ip + ":" + userAgent
	hash := md5.Sum([]byte(combined))
	return "ip:" + hex.EncodeToString(hash[:8])
}

func getClientIdentity(c *gin.Context) (string, string) {
	ip := c.ClientIP()
	userAgent := c.GetHeader("User-Agent")
	if userAgent == "" {
		userAgent = "unknown"
	}
	return ip, userAgent
}

var (
	singleImageDebouncer *DownloadDebouncer
	batchImageDebouncer  *DownloadDebouncer
)

// InitDebouncer 初始化防抖器
func InitDebouncer() {
	singleImageDebouncer = NewDownloadDebouncer(5 * time.Second)
	batchImageDebouncer = NewDownloadDebouncer(60 * time.Second)
}

type BatchDownloadRequest struct {
	Images              []string
	Platform            string
	UseCompressedLayers bool
}

type SingleDownloadRequest struct {
	Image               string
	Platform            string
	UseCompressedLayers bool
}

type tokenEntry[T any] struct {
	Request   T
	ExpiresAt time.Time
	IP        string
	UserAgent string
}

type tokenStore[T any] struct {
	mu      sync.RWMutex
	entries map[string]tokenEntry[T]
}

const downloadTokenTTL = 2 * time.Minute
const downloadTokenMaxEntries = 2000

func newTokenStore[T any]() *tokenStore[T] {
	return &tokenStore[T]{
		entries: make(map[string]tokenEntry[T]),
	}
}

func (s *tokenStore[T]) create(req T, ip, userAgent string) (string, error) {
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(tokenBytes)
	now := time.Now()
	entry := tokenEntry[T]{
		Request:   req,
		ExpiresAt: now.Add(downloadTokenTTL),
		IP:        ip,
		UserAgent: userAgent,
	}

	s.mu.Lock()
	s.cleanup(now)
	if len(s.entries) >= downloadTokenMaxEntries {
		s.mu.Unlock()
		return "", fmt.Errorf("令牌过多，请稍后再试")
	}
	s.entries[token] = entry
	s.mu.Unlock()

	return token, nil
}

func (s *tokenStore[T]) consume(token, ip, userAgent string) (T, bool) {
	var empty T
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, exists := s.entries[token]
	if !exists {
		return empty, false
	}
	if now.After(entry.ExpiresAt) {
		delete(s.entries, token)
		return empty, false
	}
	if entry.IP != ip || entry.UserAgent != userAgent {
		delete(s.entries, token)
		return empty, false
	}
	delete(s.entries, token)
	return entry.Request, true
}

func (s *tokenStore[T]) cleanup(now time.Time) {
	for token, entry := range s.entries {
		if now.After(entry.ExpiresAt) {
			delete(s.entries, token)
		}
	}
}

var batchDownloadTokens = newTokenStore[BatchDownloadRequest]()
var singleDownloadTokens = newTokenStore[SingleDownloadRequest]()

// ImageStreamer 镜像流式下载器
type ImageStreamer struct {
	concurrency   int
	remoteOptions []remote.Option
}

// ImageStreamerConfig 下载器配置
type ImageStreamerConfig struct {
	Concurrency int
}

// NewImageStreamer 创建镜像下载器
func NewImageStreamer(cfg *ImageStreamerConfig) *ImageStreamer {
	if cfg == nil {
		cfg = &ImageStreamerConfig{}
	}

	concurrency := cfg.Concurrency
	if concurrency <= 0 {
		appCfg := config.GetConfig()
		concurrency = appCfg.Download.MaxImages
		if concurrency <= 0 {
			concurrency = 10
		}
	}

	remoteOptions := []remote.Option{
		remote.WithAuth(authn.Anonymous),
		remote.WithTransport(utils.GetGlobalHTTPClient().Transport),
	}

	return &ImageStreamer{
		concurrency:   concurrency,
		remoteOptions: remoteOptions,
	}
}

// StreamOptions 下载选项
type StreamOptions struct {
	Platform            string
	Compression         bool
	UseCompressedLayers bool
}

// StreamImageToWriter 流式下载镜像到Writer
func (is *ImageStreamer) StreamImageToWriter(ctx context.Context, imageRef string, writer io.Writer, options *StreamOptions) error {
	if options == nil {
		options = &StreamOptions{UseCompressedLayers: true}
	}

	ref, err := name.ParseReference(imageRef)
	if err != nil {
		return fmt.Errorf("解析镜像引用失败: %w", err)
	}

	log.Printf("开始下载镜像: %s", ref.String())

	contextOptions := append(is.remoteOptions, remote.WithContext(ctx))

	desc, err := is.getImageDescriptor(ref, contextOptions)
	if err != nil {
		return fmt.Errorf("获取镜像描述失败: %w", err)
	}
	switch desc.MediaType {
	case types.OCIImageIndex, types.DockerManifestList:
		return is.streamMultiArchImage(ctx, desc, writer, options, imageRef)
	case types.OCIManifestSchema1, types.DockerManifestSchema2:
		return is.streamSingleImage(ctx, desc, writer, options, imageRef)
	default:
		return is.streamSingleImage(ctx, desc, writer, options, imageRef)
	}
}

// getImageDescriptor 获取镜像描述符
func (is *ImageStreamer) getImageDescriptor(ref name.Reference, options []remote.Option) (*remote.Descriptor, error) {
	return remote.Get(ref, options...)
}

func setDownloadHeaders(c *gin.Context, filename string, compressed bool) {
	c.Header("Content-Type", "application/octet-stream")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", filename))
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.Header("Expires", "0")
	if compressed {
		c.Header("Content-Encoding", "gzip")
	}
}

// writeDownloadError 仅在尚未写出响应体时返回 JSON；流已开始则只记日志，避免损坏 tar。
//
// 注意：调用点通常已经通过 setDownloadHeaders 设置过
// Content-Type: application/octet-stream 与 Content-Disposition: attachment;
// filename="*.tar"。此时若直接写 JSON，gin 只在 header 为空时才设 Content-Type，
// 于是客户端会下载到一个扩展名是 .tar、内容却是 JSON 错误信息的文件，
// 解压或 docker load 时报错，且很难判断是网络失败还是镜像损坏。
// 因此写 JSON 前必须显式清掉这些「看起来像 tar」的响应头。
func writeDownloadError(c *gin.Context, err error, message string) {
	if c.Writer.Written() {
		log.Printf("%s: %v", message, err)
		return
	}

	// 清除 tar 下载相关响应头，让客户端按 JSON 处理错误。
	// 用 Del 而非 Header(key, "")：后者仍会写出空值头，某些客户端据此
	// 仍按附件处理。gin 的 Writer.Header() 返回底层 http.Header，可直接删。
	h := c.Writer.Header()
	h.Del("Content-Disposition")
	h.Del("Content-Encoding")
	h.Del("Content-Length")
	h.Set("Content-Type", "application/json; charset=utf-8")

	c.JSON(http.StatusInternalServerError, gin.H{"error": message + ": " + err.Error()})
}

// StreamImageToGin 流式响应到Gin
func (is *ImageStreamer) StreamImageToGin(ctx context.Context, imageRef string, c *gin.Context, options *StreamOptions) error {
	if options == nil {
		options = &StreamOptions{UseCompressedLayers: true}
	}

	ref, err := name.ParseReference(imageRef)
	if err != nil {
		return fmt.Errorf("解析镜像引用失败: %w", err)
	}

	contextOptions := append(is.remoteOptions, remote.WithContext(ctx))
	desc, err := is.getImageDescriptor(ref, contextOptions)
	if err != nil {
		return fmt.Errorf("获取镜像描述失败: %w", err)
	}

	filename := strings.ReplaceAll(imageRef, "/", "_") + ".tar"
	setDownloadHeaders(c, filename, options.Compression)

	switch desc.MediaType {
	case types.OCIImageIndex, types.DockerManifestList:
		return is.streamMultiArchImage(ctx, desc, c.Writer, options, imageRef)
	case types.OCIManifestSchema1, types.DockerManifestSchema2:
		return is.streamSingleImage(ctx, desc, c.Writer, options, imageRef)
	default:
		return is.streamSingleImage(ctx, desc, c.Writer, options, imageRef)
	}
}

// streamMultiArchImage 处理多架构镜像
func (is *ImageStreamer) streamMultiArchImage(ctx context.Context, desc *remote.Descriptor, writer io.Writer, options *StreamOptions, imageRef string) error {
	img, err := is.selectPlatformImage(desc, options)
	if err != nil {
		return err
	}

	return is.streamImageLayers(ctx, img, writer, options, imageRef)
}

// streamSingleImage 处理单架构镜像
func (is *ImageStreamer) streamSingleImage(ctx context.Context, desc *remote.Descriptor, writer io.Writer, options *StreamOptions, imageRef string) error {
	img, err := desc.Image()
	if err != nil {
		return fmt.Errorf("获取镜像失败: %w", err)
	}

	return is.streamImageLayers(ctx, img, writer, options, imageRef)
}

// streamImageLayers 处理镜像层
//
// 使用命名返回值 + defer 合并 tar/gzip 的 Close 错误：Close 会 flush 缓冲区，
// 失败意味着数据没能完整写出。旧实现用 `defer xxx.Close()` 丢弃了错误，
// 客户端可能拿到被截断的 tar 却收到成功响应。
func (is *ImageStreamer) streamImageLayers(ctx context.Context, img v1.Image, writer io.Writer, options *StreamOptions, imageRef string) (err error) {
	var finalWriter io.Writer = writer

	var gzWriter *gzip.Writer
	if options.Compression {
		gzWriter = gzip.NewWriter(writer)
		finalWriter = gzWriter
	}

	tarWriter := tar.NewWriter(finalWriter)

	defer func() {
		if cerr := tarWriter.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("写入 tar 失败: %w", cerr)
		}
		if gzWriter != nil {
			if cerr := gzWriter.Close(); cerr != nil && err == nil {
				err = fmt.Errorf("压缩输出失败: %w", cerr)
			}
		}
	}()

	configFile, err := img.ConfigFile()
	if err != nil {
		return fmt.Errorf("获取镜像配置失败: %w", err)
	}

	layers, err := img.Layers()
	if err != nil {
		return fmt.Errorf("获取镜像层失败: %w", err)
	}

	log.Printf("镜像包含 %d 层", len(layers))

	return is.streamDockerFormat(ctx, tarWriter, img, layers, configFile, imageRef, options)
}

// streamDockerFormat 生成Docker格式
func (is *ImageStreamer) streamDockerFormat(ctx context.Context, tarWriter *tar.Writer, img v1.Image, layers []v1.Layer, configFile *v1.ConfigFile, imageRef string, options *StreamOptions) error {
	return is.streamDockerFormatWithReturn(ctx, tarWriter, img, layers, configFile, imageRef, nil, nil, options)
}

// streamDockerFormatWithReturn 生成Docker格式并返回manifest和repositories信息
func (is *ImageStreamer) streamDockerFormatWithReturn(ctx context.Context, tarWriter *tar.Writer, img v1.Image, layers []v1.Layer, configFile *v1.ConfigFile, imageRef string, manifestOut *map[string]interface{}, repositoriesOut *map[string]map[string]string, options *StreamOptions) error {
	configDigest, err := img.ConfigName()
	if err != nil {
		return err
	}

	configData, err := json.Marshal(configFile)
	if err != nil {
		return err
	}

	configHeader := &tar.Header{
		Name: configDigest.String() + ".json",
		Size: int64(len(configData)),
		Mode: 0644,
	}

	if err := tarWriter.WriteHeader(configHeader); err != nil {
		return err
	}
	if _, err := tarWriter.Write(configData); err != nil {
		return err
	}

	layerDigests := make([]string, len(layers))
	for i, layer := range layers {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		if err := func() error {
			digest, err := layer.Digest()
			if err != nil {
				return err
			}
			layerDigests[i] = digest.String()

			layerDir := digest.String()
			layerHeader := &tar.Header{
				Name:     layerDir + "/",
				Typeflag: tar.TypeDir,
				Mode:     0755,
			}

			if err := tarWriter.WriteHeader(layerHeader); err != nil {
				return err
			}

			var layerSize int64
			var layerReader io.ReadCloser

			if options != nil && options.UseCompressedLayers {
				layerSize, err = layer.Size()
				if err != nil {
					return err
				}
				layerReader, err = layer.Compressed()
			} else {
				layerSize, err = partial.UncompressedSize(layer)
				if err != nil {
					return err
				}
				layerReader, err = layer.Uncompressed()
			}

			if err != nil {
				return err
			}
			defer layerReader.Close()

			layerTarHeader := &tar.Header{
				Name: layerDir + "/layer.tar",
				Size: layerSize,
				Mode: 0644,
			}

			if err := tarWriter.WriteHeader(layerTarHeader); err != nil {
				return err
			}

			if _, err := io.Copy(tarWriter, layerReader); err != nil {
				return err
			}

			return nil
		}(); err != nil {
			return err
		}

		log.Printf("已处理层 %d/%d", i+1, len(layers))
	}

	singleManifest := map[string]interface{}{
		"Config":   configDigest.String() + ".json",
		"RepoTags": repoTagList(imageRef),
		"Layers": func() []string {
			var layers []string
			for _, digest := range layerDigests {
				layers = append(layers, digest+"/layer.tar")
			}
			return layers
		}(),
	}

	repositories := make(map[string]map[string]string)
	if repoName, tag, ok := splitRepoTag(imageRef); ok {
		repositories[repoName] = map[string]string{tag: configDigest.String()}
	}

	if manifestOut != nil && repositoriesOut != nil {
		*manifestOut = singleManifest
		*repositoriesOut = repositories
		return nil
	}

	manifest := []map[string]interface{}{singleManifest}

	manifestData, err := json.Marshal(manifest)
	if err != nil {
		return err
	}

	manifestHeader := &tar.Header{
		Name: "manifest.json",
		Size: int64(len(manifestData)),
		Mode: 0644,
	}

	if err := tarWriter.WriteHeader(manifestHeader); err != nil {
		return err
	}

	if _, err := tarWriter.Write(manifestData); err != nil {
		return err
	}

	repositoriesData, err := json.Marshal(repositories)
	if err != nil {
		return err
	}

	repositoriesHeader := &tar.Header{
		Name: "repositories",
		Size: int64(len(repositoriesData)),
		Mode: 0644,
	}

	if err := tarWriter.WriteHeader(repositoriesHeader); err != nil {
		return err
	}

	_, err = tarWriter.Write(repositoriesData)
	return err
}

// processImageForBatch 处理镜像的公共逻辑
func (is *ImageStreamer) processImageForBatch(ctx context.Context, img v1.Image, tarWriter *tar.Writer, imageRef string, options *StreamOptions) (map[string]interface{}, map[string]map[string]string, error) {
	layers, err := img.Layers()
	if err != nil {
		return nil, nil, fmt.Errorf("获取镜像层失败: %w", err)
	}

	configFile, err := img.ConfigFile()
	if err != nil {
		return nil, nil, fmt.Errorf("获取镜像配置失败: %w", err)
	}

	log.Printf("镜像包含 %d 层", len(layers))

	var manifest map[string]interface{}
	var repositories map[string]map[string]string

	err = is.streamDockerFormatWithReturn(ctx, tarWriter, img, layers, configFile, imageRef, &manifest, &repositories, options)
	if err != nil {
		return nil, nil, err
	}

	return manifest, repositories, nil
}

func (is *ImageStreamer) streamSingleImageForBatch(ctx context.Context, tarWriter *tar.Writer, imageRef string, options *StreamOptions) (map[string]interface{}, map[string]map[string]string, error) {
	ref, err := name.ParseReference(imageRef)
	if err != nil {
		return nil, nil, fmt.Errorf("解析镜像引用失败: %w", err)
	}

	contextOptions := append(is.remoteOptions, remote.WithContext(ctx))

	desc, err := is.getImageDescriptor(ref, contextOptions)
	if err != nil {
		return nil, nil, fmt.Errorf("获取镜像描述失败: %w", err)
	}

	var img v1.Image

	switch desc.MediaType {
	case types.OCIImageIndex, types.DockerManifestList:
		img, err = is.selectPlatformImage(desc, options)
		if err != nil {
			return nil, nil, fmt.Errorf("选择平台镜像失败: %w", err)
		}
	case types.OCIManifestSchema1, types.DockerManifestSchema2:
		img, err = desc.Image()
		if err != nil {
			return nil, nil, fmt.Errorf("获取镜像失败: %w", err)
		}
	default:
		img, err = desc.Image()
		if err != nil {
			return nil, nil, fmt.Errorf("获取镜像失败: %w", err)
		}
	}

	return is.processImageForBatch(ctx, img, tarWriter, imageRef, options)
}

// selectPlatformImage 从多架构镜像中选择合适的平台镜像
func (is *ImageStreamer) selectPlatformImage(desc *remote.Descriptor, options *StreamOptions) (v1.Image, error) {
	index, err := desc.ImageIndex()
	if err != nil {
		return nil, fmt.Errorf("获取镜像索引失败: %w", err)
	}

	manifest, err := index.IndexManifest()
	if err != nil {
		return nil, fmt.Errorf("获取索引清单失败: %w", err)
	}

	var selectedDesc *v1.Descriptor
	// availablePlatforms 收集清单里实际存在的平台，便于未命中时给出可操作的错误
	availablePlatforms := make([]string, 0, len(manifest.Manifests))
	for _, m := range manifest.Manifests {
		if m.Platform == nil {
			continue
		}
		availablePlatforms = append(availablePlatforms, formatPlatform(m.Platform))

		if options.Platform != "" {
			platformParts := strings.Split(options.Platform, "/")
			if len(platformParts) >= 2 {
				targetOS := platformParts[0]
				targetArch := platformParts[1]
				targetVariant := ""
				if len(platformParts) >= 3 {
					targetVariant = platformParts[2]
				}

				if m.Platform.OS == targetOS &&
					m.Platform.Architecture == targetArch &&
					m.Platform.Variant == targetVariant {
					selectedDesc = &m
					break
				}
			}
		} else if m.Platform.OS == "linux" && m.Platform.Architecture == "amd64" {
			selectedDesc = &m
			break
		}
	}

	if selectedDesc == nil {
		// 指定了平台却未命中：必须报错而不是静默回退到第一个 manifest。
		// 旧实现会让 platform=linux/arm64 的请求拿到 amd64 镜像，
		// docker load 后无法运行，且没有任何提示。
		if options.Platform != "" {
			if err := validatePlatformSpec(options.Platform); err != nil {
				return nil, err
			}
			return nil, fmt.Errorf(
				"该镜像不提供平台 %q，可用平台：%s",
				options.Platform, strings.Join(availablePlatforms, ", "))
		}
		// 未指定平台且没有 linux/amd64：退而选择第一个可用平台，
		// 这是「自动选择」语义下的合理默认。
		if len(manifest.Manifests) == 0 {
			return nil, fmt.Errorf("镜像索引为空，无法选择平台")
		}
		for i := range manifest.Manifests {
			if manifest.Manifests[i].Platform != nil {
				selectedDesc = &manifest.Manifests[i]
				break
			}
		}
		if selectedDesc == nil {
			selectedDesc = &manifest.Manifests[0]
		}
	}

	img, err := index.Image(selectedDesc.Digest)
	if err != nil {
		return nil, fmt.Errorf("获取选中镜像失败: %w", err)
	}

	return img, nil
}

// validatePlatformSpec 校验平台字符串格式（os/arch 或 os/arch/variant）。
func validatePlatformSpec(platform string) error {
	parts := strings.Split(strings.TrimSpace(platform), "/")
	if len(parts) < 2 || len(parts) > 3 {
		return fmt.Errorf("平台格式非法 %q，应为 os/arch 或 os/arch/variant（如 linux/arm64）", platform)
	}
	if parts[0] == "" || parts[1] == "" {
		return fmt.Errorf("平台格式非法 %q，os 与 arch 不能为空", platform)
	}
	return nil
}

// formatPlatform 将平台描述格式化为 os/arch[/variant]。
func formatPlatform(p *v1.Platform) string {
	if p == nil {
		return "unknown"
	}
	s := p.OS + "/" + p.Architecture
	if p.Variant != "" {
		s += "/" + p.Variant
	}
	return s
}

// splitRepoTag 把镜像引用拆成「仓库名」与「tag」，用于生成 docker load
// 所需的 manifest.json / repositories 条目。
//
// 不能用 strings.Split(imageRef, ":")：带端口的 registry（localhost:5000/foo/bar:v1）
// 会被切成 3 段，digest 引用（repo@sha256:...）第二段也不是 tag。
// 解析失败或为 digest 引用时返回 ok=false，调用方据此跳过 repositories 条目。
func splitRepoTag(imageRef string) (repoName, tag string, ok bool) {
	// digest 引用没有 tag 语义，不能放进 RepoTags
	if strings.Contains(imageRef, "@") {
		if ref, err := name.ParseReference(imageRef, name.WithDefaultTag("latest")); err == nil {
			// 用仓库全名保证 repositories 的 key 正确
			return ref.Context().Name(), "", false
		}
		return "", "", false
	}

	ref, err := name.ParseReference(imageRef, name.WithDefaultTag("latest"))
	if err != nil {
		return "", "", false
	}
	tagRef, isTag := ref.(name.Tag)
	if !isTag {
		return ref.Context().Name(), "", false
	}
	return ref.Context().Name(), tagRef.TagStr(), true
}

// repoTagList 生成 manifest.json 的 RepoTags。
// digest 引用不是合法 tag，返回空列表，避免 docker load 拒绝该条目。
func repoTagList(imageRef string) []string {
	repoName, tag, ok := splitRepoTag(imageRef)
	if !ok || tag == "" {
		return []string{}
	}
	return []string{repoName + ":" + tag}
}

var globalImageStreamer atomic.Pointer[ImageStreamer]

// currentImageStreamer 返回当前生效的镜像下载器（配置热更新后会被原子替换）。
func currentImageStreamer() *ImageStreamer {
	return globalImageStreamer.Load()
}

// InitImageStreamer 初始化镜像下载器
func InitImageStreamer() {
	globalImageStreamer.Store(NewImageStreamer(nil))
}

// formatPlatformText 格式化平台文本
func formatPlatformText(platform string) string {
	if platform == "" {
		return "自动选择"
	}
	return platform
}

// InitImageTarRoutes 初始化镜像下载路由
func InitImageTarRoutes(router *gin.Engine) {
	imageAPI := router.Group("/api/image")
	{
		imageAPI.GET("/download", handleDirectImageDownload)
		imageAPI.GET("/info", handleImageInfo)
		imageAPI.GET("/batch", handleSimpleBatchDownload)
		imageAPI.POST("/batch", handleSimpleBatchDownload)
	}
}

// resolveImageRef 从 query image 读取镜像引用，避免 path 段用 _ 代替 / 导致下划线歧义。
func resolveImageRef(c *gin.Context) string {
	return strings.TrimSpace(c.Query("image"))
}

// handleDirectImageDownload 处理单镜像下载
func handleDirectImageDownload(c *gin.Context) {
	imageRef := resolveImageRef(c)
	if imageRef == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少镜像参数"})
		return
	}

	platform := c.Query("platform")
	tag := c.DefaultQuery("tag", "")
	useCompressed := c.DefaultQuery("compressed", "true") == "true"

	if tag != "" && !strings.Contains(imageRef, ":") && !strings.Contains(imageRef, "@") {
		imageRef = imageRef + ":" + tag
	} else if !strings.Contains(imageRef, ":") && !strings.Contains(imageRef, "@") {
		imageRef = imageRef + ":latest"
	}

	if _, err := name.ParseReference(imageRef); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "镜像引用格式错误: " + err.Error()})
		return
	}
	if allowed, reason := utils.GlobalAccessController.CheckDockerAccess(imageRef); !allowed {
		c.JSON(http.StatusForbidden, gin.H{"error": reason})
		return
	}

	if c.Query("mode") == "prepare" {
		userID := getUserID(c)
		contentKey := generateContentFingerprint([]string{imageRef}, platform)

		if !singleImageDebouncer.ShouldAllow(userID, contentKey) {
			c.JSON(http.StatusTooManyRequests, gin.H{
				"error":       "请求过于频繁，请稍后再试",
				"retry_after": 5,
			})
			return
		}

		ip, userAgent := getClientIdentity(c)
		token, err := singleDownloadTokens.create(SingleDownloadRequest{
			Image:               imageRef,
			Platform:            platform,
			UseCompressedLayers: useCompressed,
		}, ip, userAgent)
		if err != nil {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": err.Error()})
			return
		}

		q := url.Values{}
		q.Set("image", imageRef)
		q.Set("token", token)
		c.JSON(http.StatusOK, gin.H{"download_url": "/api/image/download?" + q.Encode()})
		return
	}

	token := c.Query("token")
	if token == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少下载令牌"})
		return
	}

	ip, userAgent := getClientIdentity(c)
	req, ok := singleDownloadTokens.consume(token, ip, userAgent)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效或过期的下载令牌"})
		return
	}
	if req.Image != imageRef {
		c.JSON(http.StatusBadRequest, gin.H{"error": "下载令牌与镜像不匹配"})
		return
	}
	if allowed, reason := utils.GlobalAccessController.CheckDockerAccess(req.Image); !allowed {
		c.JSON(http.StatusForbidden, gin.H{"error": reason})
		return
	}

	options := &StreamOptions{
		Platform:            req.Platform,
		Compression:         false,
		UseCompressedLayers: req.UseCompressedLayers,
	}

	ctx := c.Request.Context()
	log.Printf("下载镜像: %s (平台: %s)", req.Image, formatPlatformText(req.Platform))

	streamer := currentImageStreamer()
	if streamer == nil {
		writeDownloadError(c, fmt.Errorf("镜像下载器未初始化"), "服务暂不可用")
		return
	}
	if err := streamer.StreamImageToGin(ctx, req.Image, c, options); err != nil {
		writeDownloadError(c, err, "镜像下载失败")
		return
	}
}

// handleSimpleBatchDownload 处理批量下载
func handleSimpleBatchDownload(c *gin.Context) {
	if c.Request.Method == http.MethodGet {
		token := c.Query("token")
		if token == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "缺少下载令牌"})
			return
		}

		ip, userAgent := getClientIdentity(c)
		req, ok := batchDownloadTokens.consume(token, ip, userAgent)
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "无效或过期的下载令牌"})
			return
		}

		if len(req.Images) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "镜像列表不能为空"})
			return
		}

		// token 有效期 2 分钟，期间配置可能已把某个镜像加入黑名单。
		// 与单镜像下载保持一致，在真正开始流式打包前重新校验一次，
		// 避免在授权窗口内下载到刚被禁止的镜像。
		for _, image := range req.Images {
			if allowed, reason := utils.GlobalAccessController.CheckDockerAccess(image); !allowed {
				c.JSON(http.StatusForbidden, gin.H{"error": reason})
				return
			}
		}

		options := &StreamOptions{
			Platform:            req.Platform,
			Compression:         false,
			UseCompressedLayers: req.UseCompressedLayers,
		}

		ctx := c.Request.Context()
		log.Printf("批量下载 %d 个镜像 (平台: %s)", len(req.Images), formatPlatformText(req.Platform))

		filename := fmt.Sprintf("batch_%d_images.tar", len(req.Images))
		setDownloadHeaders(c, filename, options.Compression)

		streamer := currentImageStreamer()
		if streamer == nil {
			writeDownloadError(c, fmt.Errorf("镜像下载器未初始化"), "服务暂不可用")
			return
		}
		if err := streamer.StreamMultipleImages(ctx, req.Images, c.Writer, options); err != nil {
			writeDownloadError(c, err, "批量镜像下载失败")
			return
		}
		return
	}

	if c.Query("mode") != "prepare" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "只支持prepare模式"})
		return
	}

	var req struct {
		Images              []string `json:"images" binding:"required"`
		Platform            string   `json:"platform"`
		UseCompressedLayers *bool    `json:"useCompressedLayers"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}

	if len(req.Images) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "镜像列表不能为空"})
		return
	}
	for _, imageRef := range req.Images {
		if allowed, reason := utils.GlobalAccessController.CheckDockerAccess(imageRef); !allowed {
			c.JSON(http.StatusForbidden, gin.H{"error": reason})
			return
		}
	}

	for i, imageRef := range req.Images {
		if !strings.Contains(imageRef, ":") && !strings.Contains(imageRef, "@") {
			req.Images[i] = imageRef + ":latest"
		}
	}
	for _, imageRef := range req.Images {
		if allowed, reason := utils.GlobalAccessController.CheckDockerAccess(imageRef); !allowed {
			c.JSON(http.StatusForbidden, gin.H{"error": reason})
			return
		}
	}

	cfg := config.GetConfig()
	if len(req.Images) > cfg.Download.MaxImages {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": fmt.Sprintf("镜像数量超过限制，最大允许: %d", cfg.Download.MaxImages),
		})
		return
	}

	userID := getUserID(c)
	contentKey := generateContentFingerprint(req.Images, req.Platform)

	if !batchImageDebouncer.ShouldAllow(userID, contentKey) {
		c.JSON(http.StatusTooManyRequests, gin.H{
			"error":       "批量下载请求过于频繁，请稍后再试",
			"retry_after": 60,
		})
		return
	}

	useCompressed := true
	if req.UseCompressedLayers != nil {
		useCompressed = *req.UseCompressedLayers
	}

	batchReq := BatchDownloadRequest{
		Images:              req.Images,
		Platform:            req.Platform,
		UseCompressedLayers: useCompressed,
	}

	ip, userAgent := getClientIdentity(c)
	token, err := batchDownloadTokens.create(batchReq, ip, userAgent)
	if err != nil {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"download_url": fmt.Sprintf("/api/image/batch?token=%s", token)})
}

// handleImageInfo 处理镜像信息查询
func handleImageInfo(c *gin.Context) {
	imageRef := resolveImageRef(c)
	if imageRef == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少镜像参数"})
		return
	}

	tag := c.DefaultQuery("tag", "latest")

	if !strings.Contains(imageRef, ":") && !strings.Contains(imageRef, "@") {
		imageRef = imageRef + ":" + tag
	}

	ref, err := name.ParseReference(imageRef)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "镜像引用格式错误: " + err.Error()})
		return
	}
	if allowed, reason := utils.GlobalAccessController.CheckDockerAccess(imageRef); !allowed {
		c.JSON(http.StatusForbidden, gin.H{"error": reason})
		return
	}

	ctx := c.Request.Context()
	streamer := currentImageStreamer()
	contextOptions := append(streamer.remoteOptions, remote.WithContext(ctx))

	desc, err := streamer.getImageDescriptor(ref, contextOptions)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取镜像信息失败: " + err.Error()})
		return
	}

	info := gin.H{
		"name":      ref.String(),
		"mediaType": desc.MediaType,
		"digest":    desc.Digest.String(),
		"size":      desc.Size,
	}

	if desc.MediaType == types.OCIImageIndex || desc.MediaType == types.DockerManifestList {
		index, err := desc.ImageIndex()
		if err == nil {
			manifest, err := index.IndexManifest()
			if err == nil {
				var platforms []string
				for _, m := range manifest.Manifests {
					if m.Platform != nil {
						platforms = append(platforms, m.Platform.OS+"/"+m.Platform.Architecture)
					}
				}
				info["platforms"] = platforms
				info["multiArch"] = true
			}
		}
	} else {
		info["multiArch"] = false
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": info})
}

// StreamMultipleImages 批量下载多个镜像
//
// 与单镜像路径一致：用命名返回值 + defer 把 tar/gzip 的 Close 错误合并进结果，
// 避免 flush 失败时客户端拿到截断内容却收到成功响应。
func (is *ImageStreamer) StreamMultipleImages(ctx context.Context, imageRefs []string, writer io.Writer, options *StreamOptions) (err error) {
	if options == nil {
		options = &StreamOptions{UseCompressedLayers: true}
	}

	var finalWriter io.Writer = writer
	var gzWriter *gzip.Writer
	if options.Compression {
		gzWriter = gzip.NewWriter(writer)
		finalWriter = gzWriter
	}

	tarWriter := tar.NewWriter(finalWriter)

	defer func() {
		if cerr := tarWriter.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("写入 tar 失败: %w", cerr)
		}
		if gzWriter != nil {
			if cerr := gzWriter.Close(); cerr != nil && err == nil {
				err = fmt.Errorf("压缩输出失败: %w", cerr)
			}
		}
	}()

	var allManifests []map[string]interface{}
	var allRepositories = make(map[string]map[string]string)

	for i, imageRef := range imageRefs {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		log.Printf("处理镜像 %d/%d: %s", i+1, len(imageRefs), imageRef)

		timeoutCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
		manifest, repositories, err := is.streamSingleImageForBatch(timeoutCtx, tarWriter, imageRef, options)
		cancel()

		if err != nil {
			log.Printf("下载镜像 %s 失败: %v", imageRef, err)
			return fmt.Errorf("下载镜像 %s 失败: %w", imageRef, err)
		}

		if manifest == nil {
			return fmt.Errorf("镜像 %s manifest数据为空", imageRef)
		}

		allManifests = append(allManifests, manifest)

		for repo, tags := range repositories {
			if allRepositories[repo] == nil {
				allRepositories[repo] = make(map[string]string)
			}
			for tag, digest := range tags {
				allRepositories[repo][tag] = digest
			}
		}
	}

	manifestData, err := json.Marshal(allManifests)
	if err != nil {
		return fmt.Errorf("序列化manifest失败: %w", err)
	}

	manifestHeader := &tar.Header{
		Name: "manifest.json",
		Size: int64(len(manifestData)),
		Mode: 0644,
	}

	if err := tarWriter.WriteHeader(manifestHeader); err != nil {
		return fmt.Errorf("写入manifest header失败: %w", err)
	}

	if _, err := tarWriter.Write(manifestData); err != nil {
		return fmt.Errorf("写入manifest数据失败: %w", err)
	}

	repositoriesData, err := json.Marshal(allRepositories)
	if err != nil {
		return fmt.Errorf("序列化repositories失败: %w", err)
	}

	repositoriesHeader := &tar.Header{
		Name: "repositories",
		Size: int64(len(repositoriesData)),
		Mode: 0644,
	}

	if err := tarWriter.WriteHeader(repositoriesHeader); err != nil {
		return fmt.Errorf("写入repositories header失败: %w", err)
	}

	if _, err := tarWriter.Write(repositoriesData); err != nil {
		return fmt.Errorf("写入repositories数据失败: %w", err)
	}

	log.Printf("批量下载完成，共处理 %d 个镜像", len(imageRefs))
	return nil
}
