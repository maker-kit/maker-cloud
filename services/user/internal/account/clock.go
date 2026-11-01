package account

import "time"

// SystemClock 是 Clock 的生产实现：直接取系统时间。测试用假时钟替换以快进过期。
type SystemClock struct{}

func (SystemClock) Now() time.Time { return time.Now() }
