package work

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// 身份契约：下游按 user 公布的 EdDSA/sub 验签。
const (
	algEdDSA    = "EdDSA"
	userIDClaim = "sub"
)

// EdDSAVerifier 是 TokenVerifier 的 EdDSA/Ed25519 实现：只验签、无签发。
// 用环境变量注入的公钥本地验 user 签发的 JWT，全程不回调 user。
// Ed25519/JWT 细节全收敛在此文件。
type EdDSAVerifier struct {
	publicKey   ed25519.PublicKey
	userIDClaim string
	timeFunc    func() time.Time
}

// NewEdDSAVerifier 从 PEM 公钥构造。公钥缺失/非法在构造期 fail fast。
func NewEdDSAVerifier(pemPublicKey, userIDClaimName string, timeFunc func() time.Time) (*EdDSAVerifier, error) {
	pub, err := parseEd25519PublicPEM(pemPublicKey)
	if err != nil {
		return nil, err
	}
	if userIDClaimName == "" {
		userIDClaimName = userIDClaim
	}
	if timeFunc == nil {
		timeFunc = time.Now
	}
	return &EdDSAVerifier{publicKey: pub, userIDClaim: userIDClaimName, timeFunc: timeFunc}, nil
}

// Verify 用公钥按契约本地验签 + 过期校验。WithValidMethods 锁死 EdDSA，堵 alg 混淆。
func (v *EdDSAVerifier) Verify(token string) (Claims, error) {
	var rc jwt.RegisteredClaims
	parsed, err := jwt.ParseWithClaims(token, &rc, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodEd25519); !ok {
			return nil, fmt.Errorf("work: 非预期签名算法 %v", t.Header["alg"])
		}
		return v.publicKey, nil
	},
		jwt.WithValidMethods([]string{algEdDSA}),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(v.timeFunc),
	)
	if err != nil || !parsed.Valid {
		return Claims{}, ErrInvalidToken
	}
	// user_id 取自契约约定的 sub 声明。
	return Claims{UserID: rc.Subject}, nil
}

func parseEd25519PublicPEM(pemStr string) (ed25519.PublicKey, error) {
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil {
		return nil, errors.New("work: 验签公钥 PEM 解码失败")
	}
	anyKey, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("work: 验签公钥解析失败: %w", err)
	}
	pub, ok := anyKey.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("work: 验签公钥不是 Ed25519")
	}
	return pub, nil
}
