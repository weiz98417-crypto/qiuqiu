-- 足球百科 RAG 层、Wikidata 实体别名库、足球 RSS 新闻流与离线评测记录
-- （2026-12-25 融合方案阶段 1，与 053 knowledge_entries 策展快知识层分层共存）。
-- 依赖 pgvector/pgvector:pg16 内置 vector 扩展（1024 维，默认 Qwen/Qwen3-Embedding-0.6B）。

CREATE EXTENSION IF NOT EXISTS vector;

CREATE TABLE IF NOT EXISTS encyclopedia_docs (
    id BIGSERIAL PRIMARY KEY,
    slug TEXT NOT NULL UNIQUE,
    title TEXT NOT NULL,
    category TEXT NOT NULL DEFAULT '',
    doc_type TEXT NOT NULL DEFAULT 'history',
    league TEXT NOT NULL DEFAULT '',
    tags JSONB NOT NULL DEFAULT '[]'::jsonb,
    source TEXT NOT NULL DEFAULT '',
    body TEXT NOT NULL,
    content_hash TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'deleted')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_encyclopedia_docs_status_cat
    ON encyclopedia_docs (status, category, league);

CREATE TABLE IF NOT EXISTS encyclopedia_chunks (
    id BIGSERIAL PRIMARY KEY,
    doc_id BIGINT NOT NULL REFERENCES encyclopedia_docs(id) ON DELETE CASCADE,
    kind TEXT NOT NULL DEFAULT 'history',
    source_path TEXT NOT NULL DEFAULT '',
    doc_title TEXT NOT NULL DEFAULT '',
    section_title TEXT NOT NULL DEFAULT '',
    title_path TEXT NOT NULL DEFAULT '',
    section_no INT NOT NULL DEFAULT 0,
    part_no INT NOT NULL DEFAULT 0,
    chunk_no INT NOT NULL DEFAULT 0,
    char_start INT NOT NULL DEFAULT 0,
    char_end INT NOT NULL DEFAULT 0,
    context_prefix TEXT NOT NULL DEFAULT '',
    body TEXT NOT NULL,
    grams TEXT NOT NULL DEFAULT '',
    grams_tsv TSVECTOR GENERATED ALWAYS AS (to_tsvector('simple', grams)) STORED,
    league TEXT NOT NULL DEFAULT '',
    tags JSONB NOT NULL DEFAULT '[]'::jsonb,
    entity_qid TEXT NOT NULL DEFAULT '',
    content_hash TEXT NOT NULL DEFAULT '',
    embedding vector(1024),
    embedding_model TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (source_path, section_no, part_no)
);

CREATE INDEX IF NOT EXISTS idx_encyclopedia_chunks_doc_id
    ON encyclopedia_chunks (doc_id);
CREATE INDEX IF NOT EXISTS idx_encyclopedia_chunks_kind
    ON encyclopedia_chunks (kind);
CREATE INDEX IF NOT EXISTS idx_encyclopedia_chunks_grams_tsv
    ON encyclopedia_chunks USING GIN (grams_tsv);
CREATE INDEX IF NOT EXISTS idx_encyclopedia_chunks_embedding_hnsw
    ON encyclopedia_chunks USING hnsw (embedding vector_cosine_ops);

CREATE TABLE IF NOT EXISTS football_entities (
    qid TEXT PRIMARY KEY,
    kind TEXT NOT NULL,
    canonical_name TEXT NOT NULL,
    aliases JSONB NOT NULL DEFAULT '[]'::jsonb,
    league TEXT NOT NULL DEFAULT '',
    fd_team_id INT NOT NULL DEFAULT 0,
    tsdb_team_id TEXT NOT NULL DEFAULT '',
    properties JSONB NOT NULL DEFAULT '{}'::jsonb,
    summary_card TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_football_entities_kind_league
    ON football_entities (kind, league);

CREATE TABLE IF NOT EXISTS encyclopedia_rss_feeds (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    url TEXT NOT NULL UNIQUE,
    enabled BOOLEAN NOT NULL DEFAULT true,
    last_fetched_at TIMESTAMPTZ,
    last_status TEXT NOT NULL DEFAULT '',
    last_error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO encyclopedia_rss_feeds (id, name, url, enabled) VALUES
    ('bbc-football', 'BBC Sport Football', 'https://feeds.bbci.co.uk/sport/football/rss.xml', true),
    ('sky-football', 'Sky Sports Football', 'https://www.skysports.com/rss/12040', true),
    ('guardian-football', 'The Guardian Football', 'https://www.theguardian.com/football/rss', true)
ON CONFLICT (id) DO NOTHING;

CREATE TABLE IF NOT EXISTS news_items (
    id BIGSERIAL PRIMARY KEY,
    source_feed TEXT NOT NULL,
    url TEXT NOT NULL,
    url_hash TEXT NOT NULL UNIQUE,
    title TEXT NOT NULL,
    title_hash TEXT NOT NULL UNIQUE,
    summary_zh TEXT NOT NULL,
    grams TEXT NOT NULL DEFAULT '',
    grams_tsv TSVECTOR GENERATED ALWAYS AS (to_tsvector('simple', grams)) STORED,
    league_tags JSONB NOT NULL DEFAULT '[]'::jsonb,
    published_at TIMESTAMPTZ NOT NULL,
    embedding vector(1024),
    embedding_model TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_news_items_published
    ON news_items (published_at DESC);
CREATE INDEX IF NOT EXISTS idx_news_items_grams_tsv
    ON news_items USING GIN (grams_tsv);

CREATE TABLE IF NOT EXISTS encyclopedia_eval_runs (
    id TEXT PRIMARY KEY,
    suite TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('running', 'passed', 'failed')),
    total INT NOT NULL DEFAULT 0,
    passed INT NOT NULL DEFAULT 0,
    hit_at_4 DOUBLE PRECISION NOT NULL DEFAULT 0,
    mrr DOUBLE PRECISION NOT NULL DEFAULT 0,
    details JSONB NOT NULL DEFAULT '{}'::jsonb,
    triggered_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_encyclopedia_eval_runs_suite_created
    ON encyclopedia_eval_runs (suite, created_at DESC);
