// Package frame 定义协议与传输的唯一接缝 —— Frame 帧头。
//
// 本质：云是个只读帧头的中转器。它反序列化帧头 source/target/kind/request_id
// 做路由，payload 当未解析的原始 JSON 原样转发，绝不触碰业务语义（decisions D4）。
// 这是与 Rust SDK 的唯一接缝，格式对齐 spec-1 冻结的帧头 JSON，改动须回架构。
package frame

import "encoding/json"

// Kind 是帧的类型，决定中转方向与配对语义。取值与 spec-1 需求 2 对齐：req/resp/event。
type Kind string

const (
	KindReq   Kind = "req"   // 请求：发起端生成 request_id，等待配对的 resp
	KindResp  Kind = "resp"  // 响应：原样带回 request_id，与本端发出的 req 配对
	KindEvent Kind = "event" // 事件：单向通知，无 request_id、无 response
)

// Role 是寻址身份里的能力 owner，表示"被调方/实现方是谁"，不表示主调方。
// 取值 ∈ {device, cloud, client}（decisions D1）。
type Role string

const (
	RoleDevice Role = "device"
	RoleCloud  Role = "cloud"
	RoleClient Role = "client"
)

// Addr 是收发方的寻址身份：role（能力 owner）+ id（抽象 key）。
//
// id 是抽象字符串 key，云不规定它从云还是局域网来 —— 云传输填云分配 id、
// 局域网填本地 id，对协议无感（decisions D15）。
type Addr struct {
	Role Role   `json:"role"`
	Id   string `json:"id"`
}

// Frame 是在传输层流动的最小单元：帧头 + payload。
//
// 云只反序列化帧头四件事 —— source/target/kind/request_id，据此路由；
// Payload 是 json.RawMessage，物理上保证"只读帧头、payload 不碰"：
// 云拿到的 payload 是未解析的原始字节，原样转发出去（decisions D4）。
type Frame struct {
	Source    Addr            `json:"source"`               // 发送方寻址身份
	Target    Addr            `json:"target"`               // 接收方寻址身份 —— 中转据此选 topic
	Kind      Kind            `json:"kind"`                 // req/resp/event
	RequestId *uint64         `json:"request_id,omitempty"` // req/resp 配对用，发起端生成；event 省略
	TraceId   *string         `json:"trace_id,omitempty"`   // 全链路追踪口子，MVP 不填（spec-1 需求 0.5）
	Payload   json.RawMessage `json:"payload"`              // ★ 业务载荷，云不解析、原样转发
}

// Decode 只反序列化帧头，payload 保持为未解析的 json.RawMessage。
//
// 这是接缝的入口：传输层收到字节后调它拿到可路由的帧头，而业务 payload
// 始终是不透明的原始字节 —— 这正是"云只读帧头"的物理实现。
func Decode(raw []byte) (Frame, error) {
	var f Frame
	if err := json.Unmarshal(raw, &f); err != nil {
		return Frame{}, err
	}
	return f, nil
}

// Encode 把 Frame 序列化回字节用于转发。payload 原样写出，不重新编码业务语义。
func Encode(f Frame) ([]byte, error) {
	return json.Marshal(f)
}
