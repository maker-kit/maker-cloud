-- works 表：community 服务领域核唯一实体（MVP 不提前拆表）。
-- work_id 为 UUID 主键（核本地签发）；publisher_user_id 取自 JWT、发布时写定不可变；
-- artifacts 以 JSONB 内聚存产物引用（只存 URL+元信息，不存二进制本体）。
CREATE TABLE IF NOT EXISTS works (
    work_id           UUID        PRIMARY KEY,
    publisher_user_id TEXT        NOT NULL,
    title             TEXT        NOT NULL,
    description       TEXT        NOT NULL DEFAULT '',
    artifacts         JSONB       NOT NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 列表按发布者过滤 + 按发布时间分页是 MVP 唯一检索形态。
CREATE INDEX IF NOT EXISTS idx_works_publisher ON works (publisher_user_id);
CREATE INDEX IF NOT EXISTS idx_works_created_at ON works (created_at DESC);
