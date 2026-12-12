// Package modelpull 提供从上游渠道拉取模型并自动创建一一映射路由的能力。
// 手动按钮（apiv1）与定时任务（puller）共用此核心，保证幂等。
package modelpull

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"llmgate/internal/adapter"
	"llmgate/internal/app"
	"llmgate/internal/models"
	"llmgate/internal/store"
)

// Options 拉取时新建路由的默认参数。
type Options struct {
	Priority int
	Weight   int
}

// Result 拉取（同步）结果。
type Result struct {
	Total   int      `json:"total"`
	Created int      `json:"created"`
	Skipped int      `json:"skipped"`
	Removed int      `json:"removed"` // 清理的不再存在的同名直通路由
	Models  []string `json:"models"`
}

// PullChannel 同步渠道的 /v1/models 与本地路由：
//   - 优先复用已有的对外模型名（下游名），把本渠道的上游模型挂到该名字下；
//   - 没有可复用名字时，才按 vendor/上游 id 新建路由（幂等）；
//   - 删除上游已不再存在、且为"同名直通"的路由（手动别名路由保留）。
//
// 复用的依据是"规范化名称"：上游官方展示名（如 DeepSeek-V4.1-Flash）与
// 已存在路由的上游 id / 展示名做归一化比较，命中说明是同一个模型，
// 于是沿用下游熟悉的 display_name，避免换渠道后下游名字集体失效。
func PullChannel(ctx context.Context, a *app.App, ch *models.Channel, opt Options) (*Result, error) {
	adpt := adapter.Get(ch.Adapter)
	if adpt == nil {
		return nil, fmt.Errorf("unknown adapter type: %s", ch.Adapter)
	}
	var infos []adapter.ModelInfo
	if lister, ok := adpt.(interface{ Models() []string }); ok {
		// 适配器自带静态模型目录（Deepgram 等没有 /v1/models 的上游）。
		for _, m := range lister.Models() {
			infos = append(infos, adapter.ModelInfo{ID: m})
		}
	} else {
		apiKey, err := a.FirstEnabledKey(ch.ID)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(ctx, time.Duration(ch.TimeoutMS)*time.Millisecond)
		defer cancel()
		resp, err := adpt.Do(ctx, adapter.ChannelFrom(ch), apiKey, adapter.TestRequest())
		if err != nil {
			return nil, err
		}
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode >= 400 {
			ct := resp.Headers["Content-Type"]
			if strings.Contains(strings.ToLower(ct), "html") {
				return nil, fmt.Errorf("upstream returned an HTML page (HTTP %d); check that base_url points to an API endpoint", resp.StatusCode)
			}
			return nil, fmt.Errorf("upstream returned %d: %s", resp.StatusCode, truncate(string(body), 200))
		}
		infos, err = adapter.ParseModelList(body)
		if err != nil {
			return nil, err
		}
	}
	if len(infos) == 0 {
		return nil, errors.New("upstream returned no usable model list")
	}

	names := make([]string, 0, len(infos))
	for _, m := range infos {
		names = append(names, m.ID)
	}
	res := &Result{Models: names}

	// 已有路由是"下游名字"的事实来源：即使原渠道已停用，名字仍应被复用。
	idx, err := buildRouteIndex(a.DB)
	if err != nil {
		return nil, err
	}

	weight := opt.Weight
	if weight <= 0 {
		weight = 1
	}
	for _, m := range infos {
		display := NamespacedName(m.ID)
		if d, ok := idx.choose(m); ok {
			display = d
		}

		exists, err := store.RouteExists(a.DB, ch.ID, display, m.ID)
		if err != nil {
			return nil, err
		}
		if exists {
			res.Skipped++
			// 回填官方展示名，后续拉取即使旧路由被清理也能稳定识别。
			if m.Name != "" {
				if err := store.SetRouteUpstreamName(a.DB, ch.ID, display, m.ID, m.Name); err != nil {
					return nil, err
				}
			}
		} else if _, err := store.CreateModelRoute(a.DB, &models.ModelRoute{
			DisplayName: display, ChannelID: ch.ID, UpstreamModel: m.ID, UpstreamName: m.Name,
			Priority: opt.Priority, Weight: weight, Enabled: 1, Custom: 0, // 自动同步路由
		}); err != nil {
			return nil, err
		} else {
			res.Created++
		}

		// 统一厂商前缀命名：仅保留 vendor/model；删除对应的纯裸名自动路由。
		if display != m.ID {
			if _, err := store.DeleteAutoBare(a.DB, ch.ID, m.ID); err != nil {
				return nil, err
			}
		}
	}
	res.Total = len(infos)

	// 清理上游已不存在的同名直通路由（确保路由信息最新、无陈旧条目）
	removed, err := store.RemoveStaleRoutes(a.DB, ch.ID, names)
	if err != nil {
		return nil, err
	}
	res.Removed = int(removed)
	return res, nil
}

// candidate 是某个规范化名称可对应的一个对外模型名及其证据强度。
type candidate struct {
	display string
	score   int // 3=官方名命中 2=上游 id 命中 1=对外名自身命中
}

// routeIndex 把已存在的路由按规范化名称建索引，用于跨渠道识别同一模型。
// tight 优先，loose 兜底（容忍 v4.1 / v4-1 / v41 等写法差异）。
type routeIndex struct {
	tight  map[string]map[string]*candidate // key -> display -> candidate
	loose  map[string]map[string]*candidate
	routes map[string]map[int64]bool // display -> route ids
}

func buildRouteIndex(db *sql.DB) (*routeIndex, error) {
	routes, err := store.ListModelRoutes(db)
	if err != nil {
		return nil, err
	}
	idx := &routeIndex{
		tight:  map[string]map[string]*candidate{},
		loose:  map[string]map[string]*candidate{},
		routes: map[string]map[int64]bool{},
	}
	for _, r := range routes {
		// 裸名自动路由正在被厂商前缀命名取代，不作为"对外名字"复用。
		if !strings.Contains(r.DisplayName, "/") {
			continue
		}
		if idx.routes[r.DisplayName] == nil {
			idx.routes[r.DisplayName] = map[int64]bool{}
		}
		idx.routes[r.DisplayName][r.ID] = true

		if r.UpstreamName != "" {
			idx.add(r.UpstreamName, r.DisplayName, 3)
		}
		idx.add(r.UpstreamModel, r.DisplayName, 2)
		idx.add(r.DisplayName, r.DisplayName, 1)
	}
	return idx, nil
}

func (idx *routeIndex) add(key, display string, score int) {
	tight := normalizeTight(key)
	if tight == "" {
		return
	}
	put := func(m map[string]map[string]*candidate, k string) {
		if m[k] == nil {
			m[k] = map[string]*candidate{}
		}
		c := m[k][display]
		if c == nil {
			c = &candidate{display: display}
			m[k][display] = c
		}
		if score > c.score {
			c.score = score
		}
	}
	put(idx.tight, tight)
	if loose := normalizeLoose(key); loose != tight {
		put(idx.loose, loose)
	}
}

// choose 为上游模型挑选可复用的对外名字。
// 先看上游官方展示名（最能代表"同一个模型"），再看上游 id。
func (idx *routeIndex) choose(m adapter.ModelInfo) (string, bool) {
	tokens := make([]string, 0, 2)
	if m.Name != "" {
		tokens = append(tokens, m.Name)
	}
	tokens = append(tokens, m.ID)
	for _, t := range tokens {
		if d, ok := idx.lookup(t); ok {
			return d, true
		}
	}
	return "", false
}

func (idx *routeIndex) lookup(token string) (string, bool) {
	if tight := normalizeTight(token); tight != "" {
		if d, ok := idx.pick(idx.tight[tight]); ok {
			return d, true
		}
	}
	if loose := normalizeLoose(token); loose != "" {
		if d, ok := idx.pick(idx.loose[loose]); ok {
			return d, true
		}
	}
	return "", false
}

func (idx *routeIndex) pick(m map[string]*candidate) (string, bool) {
	var best *candidate
	for _, c := range m {
		n := len(idx.routes[c.display])
		if best == nil ||
			c.score > best.score ||
			(c.score == best.score && n > len(idx.routes[best.display])) ||
			(c.score == best.score && n == len(idx.routes[best.display]) && c.display < best.display) {
			best = c
		}
	}
	if best == nil {
		return "", false
	}
	return best.display, true
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
