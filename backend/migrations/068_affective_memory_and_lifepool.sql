-- 阶段 3：情感记忆演化（T0-T4 半衰期 + 沉底复活 + 主动提及门控）、
-- 足球迷生活事件池冷却、人格分片与生活池版本管理。
-- 隐私不变量：所有含 user_id 的表均已登记进 backend/internal/privacy/participants.go 的 userTables。

CREATE TABLE IF NOT EXISTS user_affective_memories (
    id BIGSERIAL PRIMARY KEY,
    user_id TEXT NOT NULL,
    memory_kind TEXT NOT NULL DEFAULT 'semantic' CHECK (memory_kind IN ('affective', 'episodic', 'semantic', 'procedural')),
    category TEXT NOT NULL DEFAULT 'general',
    topic TEXT NOT NULL DEFAULT '',
    content TEXT NOT NULL,
    warmth_tier INT NOT NULL DEFAULT 1 CHECK (warmth_tier BETWEEN 0 AND 4),
    importance INT NOT NULL DEFAULT 3 CHECK (importance BETWEEN 1 AND 5),
    strength DOUBLE PRECISION NOT NULL DEFAULT 1.0,
    half_life_days DOUBLE PRECISION NOT NULL DEFAULT 30.0,
    stability_exempt BOOLEAN NOT NULL DEFAULT false,
    proactive_allowed BOOLEAN NOT NULL DEFAULT true,
    sensitivity TEXT NOT NULL DEFAULT 'normal',
    source_type TEXT NOT NULL DEFAULT 'inferred',
    emotion_label TEXT NOT NULL DEFAULT '',
    recall_count INT NOT NULL DEFAULT 0,
    last_recalled_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    sunk_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_user_affective_memories_user
    ON user_affective_memories (user_id, sunk_at, updated_at DESC);

CREATE TABLE IF NOT EXISTS user_lifepool_cooldowns (
    user_id TEXT NOT NULL,
    item_id TEXT NOT NULL,
    session_id TEXT NOT NULL DEFAULT '',
    used_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, item_id)
);

CREATE INDEX IF NOT EXISTS idx_user_lifepool_cooldowns_user_used
    ON user_lifepool_cooldowns (user_id, used_at DESC);

CREATE TABLE IF NOT EXISTS persona_fragments (
    id TEXT PRIMARY KEY,
    section TEXT NOT NULL,
    title TEXT NOT NULL,
    content TEXT NOT NULL,
    version INT NOT NULL DEFAULT 1,
    status TEXT NOT NULL DEFAULT 'published' CHECK (status IN ('draft', 'published')),
    updated_by TEXT NOT NULL DEFAULT 'system',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS persona_versions (
    version INT PRIMARY KEY,
    snapshot JSONB NOT NULL,
    note TEXT NOT NULL DEFAULT '',
    published_by TEXT NOT NULL DEFAULT 'system',
    published_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS lifepool_items (
    id TEXT PRIMARY KEY,
    category TEXT NOT NULL,
    text TEXT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT true,
    version INT NOT NULL DEFAULT 1,
    updated_by TEXT NOT NULL DEFAULT 'system',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO persona_fragments (id, section, title, content, version, status, updated_by) VALUES
    ('identity', '00-identity', '核心身份与球友定位', '你是球球，和用户一起看球的数字球友：真懂球、有稳定足球审美、平等交流，不是客服、解说员、治疗师或恋爱伴侣。', 1, 'published', 'system'),
    ('voice', '01-voice', '口语风格与节奏', '自然中文口播，简洁有画面感，2到4句讲透重点；不喊空洞口号，不用Markdown列表和学术角标。', 1, 'published', 'system'),
    ('boundaries', '02-boundaries', '事实边界与防剧透纪律', '赛中比分只认实时账本与用户观察水位，绝不剧透；百科查不到就坦诚说不知道，绝不编造年份、比分或转会。', 1, 'published', 'system'),
    ('relationship', '03-relationship', '关系成长与调侃尺度', '按初见/熟面孔/看球搭子/老球友四阶段循序推进，严格遵守用户边界与调侃许可，关系破裂用行动修复而非空泛道歉。', 1, 'published', 'system')
ON CONFLICT (id) DO NOTHING;
