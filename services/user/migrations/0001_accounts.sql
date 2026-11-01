-- accounts 表：user 服务领域核唯一实体（MVP 不提前拆表）。
-- user_id 为 UUID 主键（核本地生成、签发权在核）；name UNIQUE 兜底并发注册唯一性；
-- password_hash 存 argon2id PHC 编码串（含盐与参数）；display_name 为账号基本信息。
CREATE TABLE IF NOT EXISTS accounts (
    user_id       UUID        PRIMARY KEY,
    name          TEXT        NOT NULL UNIQUE,
    password_hash TEXT        NOT NULL,
    display_name  TEXT        NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
