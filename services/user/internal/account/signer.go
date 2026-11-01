package account

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// algEdDSA 是事务级身份契约锁定的签名算法名；userIDClaim 是 user_id 承载的声明字段。
const (
	algEdDSA     = "EdDSA"
	userIDClaim  = "sub"
	signerIssuer = "maker-cloud/user"
)

// EdDSASigner 是 TokenSigner 的 EdDSA/Ed25519 实现。
// user 既签发（私钥）又自验（公钥）——这是 user 相对下游「只验不签」的本质差异。
// Ed25519/JWT 细节全收敛在此文件，不外泄进核逻辑或门面。
type EdDSASigner struct {
	privateKey ed25519.PrivateKey
	publicKey  ed25519.PublicKey
	publicPEM  string        // 对外公布的公钥 PEM，随契约下发
	timeFunc   func() time.Time
}

// NewEdDSASigner 从 PEM 私钥构造。公钥由私钥派生（PEM 公钥若单独注入亦可，此处派生最省心）。
// 密钥缺失/非法在构造期 fail fast——不运行到一半才暴露接缝断裂。
func NewEdDSASigner(privatePEM string, timeFunc func() time.Time) (*EdDSASigner, error) {
	priv, err := parseEd25519PrivatePEM(privatePEM)
	if err != nil {
		return nil, err
	}
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("account: 无法从私钥派生 Ed25519 公钥")
	}
	pubPEM, err := marshalEd25519PublicPEM(pub)
	if err != nil {
		return nil, err
	}
	if timeFunc == nil {
		timeFunc = time.Now
	}
	return &EdDSASigner{
		privateKey: priv,
		publicKey:  pub,
		publicPEM:  pubPEM,
		timeFunc:   timeFunc,
	}, nil
}

// Sign 用 Ed25519 私钥签 JWT（sub=user_id, iss, iat, exp）。
func (s *EdDSASigner) Sign(c Claims) (string, error) {
	tok := jwt.NewWithClaims(jwt.SigningMethodEdDSA, jwt.RegisteredClaims{
		Subject:   c.Subject,
		Issuer:    c.Issuer,
		IssuedAt:  jwt.NewNumericDate(c.IssuedAt),
		ExpiresAt: jwt.NewNumericDate(c.ExpiresAt),
	})
	return tok.SignedString(s.privateKey)
}

// Verify 用公钥按契约（EdDSA、sub）本地验签 + 过期校验。
// WithValidMethods 锁死 EdDSA，堵 alg 混淆攻击。失败一律 ErrInvalidToken。
func (s *EdDSASigner) Verify(token string) (Claims, error) {
	var rc jwt.RegisteredClaims
	parsed, err := jwt.ParseWithClaims(token, &rc, func(t *jwt.Token) (interface{}, error) {
		// keyFunc 再核一次算法，防止伪造 header 绕过。
		if _, ok := t.Method.(*jwt.SigningMethodEd25519); !ok {
			return nil, fmt.Errorf("account: 非预期签名算法 %v", t.Header["alg"])
		}
		return s.publicKey, nil
	},
		jwt.WithValidMethods([]string{algEdDSA}),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(s.timeFunc),
	)
	if err != nil || !parsed.Valid {
		return Claims{}, ErrInvalidToken
	}
	return Claims{
		Subject:   rc.Subject,
		Issuer:    rc.Issuer,
		IssuedAt:  numericToTime(rc.IssuedAt),
		ExpiresAt: numericToTime(rc.ExpiresAt),
	}, nil
}

// Contract 公布验签契约：下游凭 algorithm/public_key/user_id_claim 即可本地验签。
func (s *EdDSASigner) Contract() Contract {
	return Contract{
		Algorithm:   algEdDSA,
		PublicKey:   s.publicPEM,
		UserIDClaim: userIDClaim,
	}
}

func numericToTime(nd *jwt.NumericDate) time.Time {
	if nd == nil {
		return time.Time{}
	}
	return nd.Time
}

// parseEd25519PrivatePEM 解析 PKCS#8 PEM 私钥为 Ed25519 私钥。
func parseEd25519PrivatePEM(pemStr string) (ed25519.PrivateKey, error) {
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil {
		return nil, errors.New("account: 签名私钥 PEM 解码失败")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("account: 签名私钥解析失败: %w", err)
	}
	priv, ok := key.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("account: 签名私钥不是 Ed25519")
	}
	return priv, nil
}

// marshalEd25519PublicPEM 把 Ed25519 公钥编码成 PKIX PEM 串，供契约对外公布。
func marshalEd25519PublicPEM(pub ed25519.PublicKey) (string, error) {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return "", err
	}
	block := &pem.Block{Type: "PUBLIC KEY", Bytes: der}
	return string(pem.EncodeToMemory(block)), nil
}
