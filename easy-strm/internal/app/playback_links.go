package app

import "easy-strm/internal/service"

// sharedPlaybackLinks 进程内唯一的直链缓存：/direct-link（自有网盘、小号秒传）与 /share-strm 共用。
var sharedPlaybackLinks = service.NewPlaybackLinks()
