package service

import (
	"context"
	"sync"
	"time"

	"easy-strm/internal/pkg/logger"
)

// EmbyMonitorCollector 周期采集所有已启用 Emby 实例。
type EmbyMonitorCollector struct {
	service         *EmbyMonitorService
	sessionInterval time.Duration
	itemInterval    time.Duration
	mu              sync.Mutex
	cancel          context.CancelFunc
}

// NewEmbyMonitorCollector 创建后台采集器。
func NewEmbyMonitorCollector(service *EmbyMonitorService) *EmbyMonitorCollector {
	return &EmbyMonitorCollector{service: service, sessionInterval: 30 * time.Second, itemInterval: 5 * time.Minute}
}

// Start 启动采集器；重复调用不会创建额外协程。
func (c *EmbyMonitorCollector) Start() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	go c.run(ctx)
}

// Stop 停止采集器。
func (c *EmbyMonitorCollector) Stop() {
	c.mu.Lock()
	if c.cancel != nil {
		c.cancel()
		c.cancel = nil
	}
	c.mu.Unlock()
}

func (c *EmbyMonitorCollector) run(ctx context.Context) {
	c.collectSessions()
	c.collectItems()
	sessions := time.NewTicker(c.sessionInterval)
	items := time.NewTicker(c.itemInterval)
	defer sessions.Stop()
	defer items.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-sessions.C:
			c.collectSessions()
		case <-items.C:
			c.collectItems()
		}
	}
}

func (c *EmbyMonitorCollector) collectSessions() {
	servers, err := c.service.servers.List()
	if err != nil {
		logger.Warnf("[EmbyMonitorCollector] 查询实例失败: %v", err)
		return
	}
	for _, server := range servers {
		if server.Enabled {
			if err = c.service.CollectSessions(server.ID); err != nil {
				logger.Warnf("[EmbyMonitorCollector] 采集实例 %s 会话失败: %v", server.Name, err)
			}
		}
	}
}
func (c *EmbyMonitorCollector) collectItems() {
	servers, err := c.service.servers.List()
	if err != nil {
		return
	}
	for _, server := range servers {
		if server.Enabled {
			if err = c.service.CollectItems(server.ID); err != nil {
				logger.Warnf("[EmbyMonitorCollector] 同步实例 %s 媒体失败: %v", server.Name, err)
			}
		}
	}
}
