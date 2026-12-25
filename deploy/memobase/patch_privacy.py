"""Apply only to the audited immutable upstream image; reject source drift."""
import ast
import hashlib
import json
from pathlib import Path
import sys


def replace_nodes(source, changes):
    lines = source.splitlines(keepends=True)
    for start, stop, replacement in sorted(changes, reverse=True):
        lines[start:stop] = [replacement]
    return "".join(lines)


def patch(root):
    manifest = json.loads(Path(__file__).with_name("source-manifest.json").read_text())
    for name, expected in manifest.items():
        path = root / name
        if hashlib.sha256(path.read_bytes()).hexdigest() != expected:
            raise RuntimeError(f"Unsupported Memobase source: {name}")

    for name in manifest:
        if not (name.startswith("memobase_server/controllers/") or
                name.startswith("memobase_server/api_layer/")):
            continue
        path = root / name
        source = path.read_text()
        tree = ast.parse(source)
        changes = []
        is_api = name.startswith("memobase_server/api_layer/")
        for node in tree.body:
            if not isinstance(node, ast.AsyncFunctionDef):
                continue
            argnames = [argument.arg for argument in node.args.args]
            if "user_id" not in argnames and node.name != "create_user":
                continue
            if node.name == "delete_user":
                body = ("    return await _privacy.delete_api(request, user_id)\n" if is_api
                        else "    return await _privacy.delete_controller(user_id, project_id)\n")
                changes.append((node.body[0].lineno - 1, node.end_lineno, body))
            else:
                background = name.endswith("controllers/buffer_background.py")
                changes.append((node.lineno - 1, node.lineno - 1,
                                f"@_privacy.guarded(api={is_api}, background={background})\n"))
        if changes:
            source = replace_nodes(source, changes)
            source = "from memobase_server import privacy as _privacy\n" + source
            ast.parse(source)
            path.write_text(source)

    for name, function in (("memobase_server/llms/__init__.py", "llm_complete"),
                           ("memobase_server/llms/embeddings/__init__.py", "get_embedding")):
        path = root / name
        source = path.read_text()
        node = next(function_node for function_node in ast.parse(source).body if isinstance(function_node, ast.AsyncFunctionDef)
                    and function_node.name == function)
        source = replace_nodes(source, [(node.body[0].lineno - 1, node.body[0].lineno - 1,
                                        "    await _privacy.checkpoint()\n")])
        source = source.replace("        latency =", "        await _privacy.checkpoint()\n        latency =")
        source = source.replace("        latency_ms =", "        await _privacy.checkpoint()\n        latency_ms =")
        source = "from memobase_server import privacy as _privacy\n" + source
        ast.parse(source)
        path.write_text(source)
    for path in (root / "memobase_server/llms").rglob("*.py"):
        source = path.read_text()
        source = source.replace("AsyncOpenAI(\n", "AsyncOpenAI(\n            max_retries=0,\n")
        path.write_text(source)

    path = root / "memobase_server/connectors.py"
    source = path.read_text()
    source = source.replace('LOG.info(f"Database URL: {DATABASE_URL}")',
                            'LOG.info("Database connection configured")')
    source = source.replace('LOG.info(f"Redis URL: {REDIS_URL}")',
                            'LOG.info("Redis connection configured")')
    path.write_text(source)

    path = root / "api.py"
    source = path.read_text()
    source = source.replace("    init_redis_pool()", "    privacy.initialize()\n    init_redis_pool()", 1)
    source += '''
from fastapi import Request
from memobase_server import privacy
from memobase_server.models.response import UUID

@app.get("/api/v1/privacy/users/{user_id}", tags=["privacy"])
async def privacy_attestation(request: Request, user_id: UUID):
    return await privacy.attestation_api(request, user_id)

@app.get("/api/v1/privacy/runtime", tags=["privacy"])
async def privacy_runtime(request: Request):
    return await privacy.runtime_api(request)
'''
    ast.parse(source)
    path.write_text(source)

    path = root / "memobase_server/struct_logger.py"
    source = path.read_text()
    source = source.replace("def configure_logger():", '''def privacy_redact(logger, method, event):
    if event.get("user_id") or method in ("error", "exception", "warning", "critical"):
        event["event"] = "Memobase operation " + method
    for key in ("user_id", "exc_info", "exception", "stack", "__internal_traceback"):
        event.pop(key, None)
    if event.get("errmsg"):
        event["errmsg"] = "Operation failed"
    http = event.get("http")
    if http:
        http["url"] = "/api/v1/[redacted]"
        event["event"] = "Memobase HTTP " + str(http.get("status_code", ""))
    return event


def configure_logger():''')
    source = source.replace("    shared_processors = [", "    logging.getLogger('uvicorn.access').disabled = True\n    shared_processors = [", 1)
    source = source.replace("        structlog.processors.TimeStamper", "        privacy_redact,\n        structlog.processors.TimeStamper", 1)
    path.write_text(source)


if __name__ == "__main__":
    patch(Path(sys.argv[1]))
