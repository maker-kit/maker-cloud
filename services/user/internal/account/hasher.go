package account

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Argon2idHasher 是 PasswordHasher 的 argon2id 实现。
// 选 argon2id：内存硬、抗 GPU 爆破、OWASP 首选；代价参数编码进哈希串，调强不破坏旧数据。
type Argon2idHasher struct {
	memory      uint32 // KiB
	iterations  uint32
	parallelism uint8
	saltLen     uint32
	keyLen      uint32
}

// NewArgon2idHasher 以 OWASP 基线参数构造：memory=64MB, iterations=3, parallelism=1。
func NewArgon2idHasher() *Argon2idHasher {
	return &Argon2idHasher{
		memory:      64 * 1024,
		iterations:  3,
		parallelism: 1,
		saltLen:     16,
		keyLen:      32,
	}
}

// NewArgon2idHasherWithParams 以自定义代价参数构造。
// 生产用 NewArgon2idHasher 的 OWASP 基线；测试（PBT）用极低参数压低单次哈希成本——
// 哈希往返/明文不落盘等不变量与参数强弱无关，低参数不削弱属性的有效性。
func NewArgon2idHasherWithParams(memory, iterations uint32, parallelism uint8) *Argon2idHasher {
	return &Argon2idHasher{
		memory:      memory,
		iterations:  iterations,
		parallelism: parallelism,
		saltLen:     16,
		keyLen:      32,
	}
}

// Hash 生成随机盐，派生 argon2id 哈希，编码成自描述的 PHC 串（含算法/参数/盐/哈希）。
func (h *Argon2idHasher) Hash(password string) (string, error) {
	salt := make([]byte, h.saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, h.iterations, h.memory, h.parallelism, h.keyLen)

	// PHC 串：$argon2id$v=19$m=...,t=...,p=...$<b64 salt>$<b64 hash>
	encoded := fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		h.memory, h.iterations, h.parallelism,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	)
	return encoded, nil
}

// Verify 用编码串自带的参数与盐重算哈希，常数时间比对。
func (h *Argon2idHasher) Verify(password, encodedHash string) (bool, error) {
	params, salt, key, err := decodePHC(encodedHash)
	if err != nil {
		return false, err
	}
	other := argon2.IDKey([]byte(password), salt, params.iterations, params.memory, params.parallelism, uint32(len(key)))
	// 常数时间比对，不给计时侧信道。
	if subtle.ConstantTimeCompare(key, other) == 1 {
		return true, nil
	}
	return false, nil
}

type phcParams struct {
	memory      uint32
	iterations  uint32
	parallelism uint8
}

// decodePHC 解析 argon2id 的 PHC 编码串。
func decodePHC(encoded string) (phcParams, []byte, []byte, error) {
	parts := strings.Split(encoded, "$")
	// ["", "argon2id", "v=19", "m=...,t=...,p=...", salt, hash]
	if len(parts) != 6 || parts[1] != "argon2id" {
		return phcParams{}, nil, nil, errors.New("account: 无效的密码哈希编码")
	}

	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil {
		return phcParams{}, nil, nil, err
	}
	if version != argon2.Version {
		return phcParams{}, nil, nil, errors.New("account: 不兼容的 argon2 版本")
	}

	var p phcParams
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.memory, &p.iterations, &p.parallelism); err != nil {
		return phcParams{}, nil, nil, err
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return phcParams{}, nil, nil, err
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return phcParams{}, nil, nil, err
	}
	return p, salt, key, nil
}
