FROM ghcr.io/memodb-io/memobase@sha256:1647d7c706434273f9b5738cadec767ff9b90af0010156198740a191a1e0262f
COPY privacy.py privacy_schema.sql /app/memobase_server/
COPY patch_privacy.py source-manifest.json /tmp/qiuqiu-privacy/
RUN /app/.venv/bin/python /tmp/qiuqiu-privacy/patch_privacy.py /app && \
    /app/.venv/bin/python -m compileall -q /app/memobase_server /app/api.py
LABEL org.qiuqiu.memobase.privacy-contract="qiuqiu.memobase-erasure.v1"
