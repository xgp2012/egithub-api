package utils

import (
	"fmt"
	"strings"

	"egithubapi/config"
	"github.com/google/go-containerregistry/pkg/name"
)

// ResourceType 资源类型
type ResourceType string

const (
	ResourceTypeGitHub ResourceType = "github"
	ResourceTypeDocker ResourceType = "docker"
)

// AccessController 统一访问控制器
type AccessController struct {
}

// DockerImageInfo Docker镜像信息
type DockerImageInfo struct {
	Namespace  string
	Repository string
	Tag        string
	FullName   string
}

// GlobalAccessController 全局访问控制器实例
var GlobalAccessController = &AccessController{}

// ParseDockerImage 解析 Docker 镜像引用。
//
// 手工按 ":" 和 "/" 切分会算错三类常见引用，进而导致 [access] 黑白名单被绕过
// 或误判：
//   - digest 引用   ghcr.io/owner/app@sha256:abc…
//   - 带端口的仓库   localhost:5000/owner/app
//   - 多级仓库       ghcr.io/owner/team/app
//
// 因此统一交给 go-containerregistry 的 name 包解析，保证与 Registry 请求、
// 离线打包使用同一套规则。解析失败时回退到保守的启发式结果，保证
// 「无法解析的引用」不会被误放行。
func (ac *AccessController) ParseDockerImage(image string) DockerImageInfo {
	raw := strings.TrimSpace(strings.TrimPrefix(image, "docker://"))
	if raw == "" {
		return DockerImageInfo{Namespace: "library", Repository: "", Tag: "latest", FullName: "library/"}
	}

	info := DockerImageInfo{Tag: "latest"}

	ref, err := name.ParseReference(raw, name.WithDefaultTag("latest"))
	if err == nil {
		// 用 repository 串判断引用类型：Digest 只有 identifier，Tag 有 tag
		switch r := ref.(type) {
		case name.Digest:
			info.Tag = r.DigestStr()
		case name.Tag:
			info.Tag = r.TagStr()
		}

		// RepositoryStr() 形如 library/nginx、owner/team/app（已去掉 registry 前缀）
		// 但单段仓库（如 127.0.0.1:5000/nginx）不带 library/ 前缀，
		// 这里统一补成 Docker Hub 的 library/xxx 形式，保证黑白名单匹配一致。
		repoStr := ref.Context().RepositoryStr()
		if !strings.Contains(repoStr, "/") {
			repoStr = "library/" + repoStr
		}
		info.FullName = repoStr
		if idx := strings.Index(repoStr, "/"); idx != -1 {
			info.Namespace = repoStr[:idx]
			info.Repository = repoStr[idx+1:]
		} else {
			info.Namespace = "library"
			info.Repository = repoStr
		}
		return info
	}

	// 解析失败：尽力从原始串还原 repository，避免空白 FullName 让
	// 黑名单的「精确相等」判断失效。
	repoPart := raw
	if idx := strings.Index(repoPart, "@"); idx != -1 {
		repoPart = repoPart[:idx]
	}
	// 去掉末尾 tag（最后一个冒号之后不含 "/" 才是 tag）
	if idx := strings.LastIndex(repoPart, ":"); idx != -1 {
		if !strings.Contains(repoPart[idx+1:], "/") {
			info.Tag = repoPart[idx+1:]
			repoPart = repoPart[:idx]
		}
	}
	// 去掉 registry 前缀（首段含 "." 或 ":" 视为 registry）
	if idx := strings.Index(repoPart, "/"); idx != -1 {
		first := repoPart[:idx]
		if strings.Contains(first, ".") || strings.Contains(first, ":") || first == "localhost" {
			repoPart = repoPart[idx+1:]
		}
	}
	repoPart = strings.Trim(repoPart, "/")
	if repoPart == "" {
		repoPart = raw
	}
	info.FullName = strings.ToLower(repoPart)
	if idx := strings.Index(repoPart, "/"); idx != -1 {
		info.Namespace = strings.ToLower(repoPart[:idx])
		info.Repository = strings.ToLower(repoPart[idx+1:])
	} else {
		info.Namespace = "library"
		info.Repository = strings.ToLower(repoPart)
	}
	fmt.Printf("提示: 镜像引用 %q 无法被标准解析，已按 %q 做访问控制判断\n", raw, info.FullName)
	return info
}

// CheckDockerAccess 检查Docker镜像访问权限
func (ac *AccessController) CheckDockerAccess(image string) (allowed bool, reason string) {
	cfg := config.GetConfig()

	imageInfo := ac.ParseDockerImage(image)

	if len(cfg.Access.WhiteList) > 0 {
		if !ac.matchImageInList(imageInfo, cfg.Access.WhiteList) {
			return false, "不在Docker镜像白名单内"
		}
	}

	if len(cfg.Access.BlackList) > 0 {
		if ac.matchImageInList(imageInfo, cfg.Access.BlackList) {
			return false, "Docker镜像在黑名单内"
		}
	}

	return true, ""
}

// CheckGitHubAccess 检查GitHub仓库访问权限
func (ac *AccessController) CheckGitHubAccess(matches []string) (allowed bool, reason string) {
	if len(matches) < 2 {
		return false, "无效的GitHub仓库格式"
	}

	cfg := config.GetConfig()

	if len(cfg.Access.WhiteList) > 0 && !ac.checkList(matches, cfg.Access.WhiteList) {
		return false, "不在GitHub仓库白名单内"
	}

	if len(cfg.Access.BlackList) > 0 && ac.checkList(matches, cfg.Access.BlackList) {
		return false, "GitHub仓库在黑名单内"
	}

	return true, ""
}

// matchImageInList 检查Docker镜像是否在指定列表中
func (ac *AccessController) matchImageInList(imageInfo DockerImageInfo, list []string) bool {
	fullName := strings.ToLower(imageInfo.FullName)
	namespace := strings.ToLower(imageInfo.Namespace)

	for _, item := range list {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == "" {
			continue
		}

		if fullName == item {
			return true
		}

		if item == namespace || item == namespace+"/*" {
			return true
		}

		if strings.HasSuffix(item, "*") {
			prefix := strings.TrimSuffix(item, "*")
			if strings.HasPrefix(fullName, prefix) {
				return true
			}
		}

		if strings.HasPrefix(item, "*/") {
			repoPattern := strings.TrimPrefix(item, "*/")
			if strings.HasSuffix(repoPattern, "*") {
				repoPrefix := strings.TrimSuffix(repoPattern, "*")
				if strings.HasPrefix(imageInfo.Repository, repoPrefix) {
					return true
				}
			} else {
				if strings.ToLower(imageInfo.Repository) == repoPattern {
					return true
				}
			}
		}

		if strings.HasPrefix(fullName, item+"/") {
			return true
		}
	}
	return false
}

// checkList GitHub仓库检查逻辑
func (ac *AccessController) checkList(matches, list []string) bool {
	if len(matches) < 2 {
		return false
	}

	username := strings.ToLower(strings.TrimSpace(matches[0]))
	repoName := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(matches[1], ".git")))
	fullRepo := username + "/" + repoName

	for _, item := range list {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == "" {
			continue
		}

		if fullRepo == item {
			return true
		}

		if item == username || item == username+"/*" {
			return true
		}

		if strings.HasSuffix(item, "*") {
			prefix := strings.TrimSuffix(item, "*")
			if strings.HasPrefix(fullRepo, prefix) {
				return true
			}
		}

		if strings.HasPrefix(fullRepo, item+"/") {
			return true
		}

		if strings.HasPrefix(item, "*/") {
			p := item[2:]
			if p == repoName || (strings.HasSuffix(p, "*") && strings.HasPrefix(repoName, p[:len(p)-1])) {
				return true
			}
		}
	}
	return false
}
