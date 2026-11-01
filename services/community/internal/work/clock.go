package work

import (
	"time"

	"github.com/google/uuid"
)

// SystemClock 是 Clock 的生产实现。
type SystemClock struct{}

func (SystemClock) Now() time.Time { return time.Now() }

// UUIDGenerator 是 IDGenerator 的生产实现：work_id = UUID v4。
type UUIDGenerator struct{}

func (UUIDGenerator) NewID() string { return uuid.NewString() }
