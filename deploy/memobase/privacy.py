"""Erasure fence for the pinned Memobase 0.0.42 image.

The durable operation claim supplements the advisory lease: losing a PostgreSQL
session must never turn an unfinished operation into evidence of completion.
Claims left by a crashed runtime require a controlled, scoped reclaim after that
runtime has been independently proven stopped. No age or missing DB PID suffices.
"""
import asyncio
import contextvars
import functools
import inspect
import os
from contextlib import asynccontextmanager
from pathlib import Path
from uuid import UUID, uuid4

from sqlalchemy import create_engine, text

CONTRACT = "qiuqiu.memobase-erasure.v1"
OWNER_ID = str(uuid4())
TABLES = ("users", "user_profiles", "general_blobs", "buffer_zones",
          "user_events", "user_event_gists", "user_statuses")
_current = contextvars.ContextVar("qiuqiu_privacy_lease", default=None)
_lease_engine = None


class Fenced(BaseException):
    """Bypass upstream broad Exception handlers which can continue processing."""


class Unavailable(BaseException):
    """Fail closed without returning DB parameters or user payloads."""


def user_uuid(value):
    return str(UUID(str(value)))


async def _thread(call):
    task = asyncio.create_task(asyncio.to_thread(call))
    try:
        return await asyncio.shield(task)
    except asyncio.CancelledError:
        while not task.done():
            try:
                await asyncio.shield(task)
            except asyncio.CancelledError:
                continue
        task.result()
        raise


async def _cleanup(lease):
    task = asyncio.create_task(lease.close())
    while not task.done():
        try:
            await asyncio.shield(task)
        except asyncio.CancelledError:
            continue
        except Exception:
            break
    try:
        task.result()
    except Exception:
        raise Unavailable() from None


def _engine():
    from .connectors import DB_ENGINE
    return DB_ENGINE


def _leases():
    global _lease_engine
    if _lease_engine is None:
        _lease_engine = create_engine(os.environ["DATABASE_URL"], pool_size=20,
                                      max_overflow=0, pool_timeout=5,
                                      pool_pre_ping=True)
    return _lease_engine


def initialize():
    with _engine().begin() as conn:
        conn.execute(text("SELECT pg_advisory_xact_lock(724617, 1)"))
        conn.execute(text(Path(__file__).with_name("privacy_schema.sql").read_text()))
    from .env import CONFIG
    if CONFIG.llm_style != "openai":
        raise RuntimeError("Privacy image requires openai mode without remote context caching")
    if not os.environ.get("ACCESS_TOKEN", "").strip():
        raise RuntimeError("Privacy image requires explicit ACCESS_TOKEN")


class Lease:
    def __init__(self, user_id, exclusive=False):
        self.user_id = user_uuid(user_id)
        self.exclusive = exclusive
        self.conn = None
        self.token = str(uuid4())
        self.claimed = False
        self.active = False
        self.task = asyncio.current_task()
        self.mutex = asyncio.Lock()
        self.monitor = None

    def query(self, sql, args=None):
        with self.conn.cursor() as cur:
            cur.execute(sql, args or ())
            return cur.fetchone() if cur.description else None

    async def open(self):
        def connect():
            self.conn = _leases().raw_connection()
            self.conn.driver_connection.autocommit = True
            self.query("SET statement_timeout = '5s'")
            self.query("SET lock_timeout = '5s'")
        await _thread(connect)

    async def try_acquire(self):
        name = "pg_try_advisory_lock" if self.exclusive else "pg_try_advisory_lock_shared"
        async with self.mutex:
            row = await _thread(lambda: self.query(
                f"SELECT {name}(hashtextextended(%s, 724617))", (self.user_id,)))
        self.active = bool(row[0])
        return self.active

    async def assert_allowed(self):
        if not self.active:
            raise Unavailable()
        async with self.mutex:
            try:
                row = await _thread(lambda: self.query(
                    "SELECT EXISTS(SELECT 1 FROM qiuqiu_privacy_tombstones WHERE user_id=%s::uuid)",
                    (self.user_id,)))
            except Exception:
                raise Unavailable() from None
        if row[0]:
            raise Fenced()

    async def register(self):
        async with self.mutex:
            self.claimed = True
            await _thread(lambda: self.query(
                "INSERT INTO qiuqiu_privacy_operations(token,user_id,owner_id) VALUES(%s::uuid,%s::uuid,%s::uuid)",
                (self.token, self.user_id, OWNER_ID)))
        self.monitor = asyncio.create_task(self.watch())

    async def watch(self):
        try:
            while True:
                await asyncio.sleep(0.25)
                async with self.mutex:
                    await _thread(lambda: self.query("SELECT 1"))
        except asyncio.CancelledError:
            pass
        except Exception:
            self.task.cancel()

    async def close(self):
        try:
            if self.monitor:
                self.monitor.cancel()
                await self.monitor
            if self.claimed:
                def unregister():
                    with _engine().begin() as conn:
                        conn.execute(text("DELETE FROM qiuqiu_privacy_operations WHERE token=:token"),
                                     {"token": self.token})
                await _thread(unregister)
        finally:
            if self.conn:
                def disconnect():
                    try:
                        if self.active:
                            self.query("SELECT pg_advisory_unlock_all()")
                        self.query("RESET statement_timeout")
                        self.query("RESET lock_timeout")
                        self.conn.driver_connection.autocommit = False
                    except Exception:
                        self.conn.invalidate()
                    finally:
                        self.conn.close()
                        self.conn = None
                        self.active = False
                await _thread(disconnect)


@asynccontextmanager
async def operation(user_id):
    user_id = user_uuid(user_id)
    parent = _current.get()
    if parent and parent.user_id == user_id and parent.task is asyncio.current_task():
        await parent.assert_allowed()
        yield
        return
    lease = Lease(user_id)
    context = None
    try:
        await lease.open()
        while not await lease.try_acquire():
            if await _thread(lambda: fenced(user_id)):
                raise Fenced()
            await asyncio.sleep(0.05)
        await lease.assert_allowed()
        await lease.register()
        context = _current.set(lease)
        yield
    except (Fenced, Unavailable, asyncio.CancelledError):
        raise
    except Exception:
        raise Unavailable() from None
    finally:
        if context is not None:
            _current.reset(context)
        await _cleanup(lease)


def fenced(user_id):
    with _engine().connect() as conn:
        return bool(conn.execute(text(
            "SELECT EXISTS(SELECT 1 FROM qiuqiu_privacy_tombstones WHERE user_id=:id)"),
            {"id": user_id}).scalar())


async def checkpoint():
    lease = _current.get()
    if lease is not None:
        await lease.assert_allowed()


def guarded(api=False, background=False):
    def decorate(fn):
        signature = inspect.signature(fn)
        @functools.wraps(fn)
        async def wrapped(*args, **kwargs):
            bound = signature.bind(*args, **kwargs)
            subject = bound.arguments.get("user_id")
            if subject is None and fn.__name__ == "create_user":
                data = bound.arguments.get("user_data", bound.arguments.get("data"))
                subject = getattr(data, "id", None)
                if subject is None:
                    data.id = uuid4()
                    subject = data.id
            if subject is None:
                raise RuntimeError("Privacy guard has no user identity")
            try:
                async with operation(subject):
                    return await fn(*args, **kwargs)
            except Fenced:
                if background:
                    return None
                if api:
                    return response(404 if fn.__name__ == "get_user" else 410,
                                    "User has been erased")
                raise
            except Unavailable:
                if background:
                    return None
                if api:
                    return response(503, "Privacy execution barrier unavailable")
                raise
        wrapped.__signature__ = signature
        return wrapped
    return decorate


def response(status, message, data=None):
    from fastapi.responses import JSONResponse
    return JSONResponse(status_code=status, content={
        "errno": status if status != 200 else 0, "errmsg": message, "data": data})


def mark_pending(user_id):
    with _engine().begin() as conn:
        conn.execute(text("""INSERT INTO qiuqiu_privacy_tombstones(user_id,state)
            VALUES(:id,'pending') ON CONFLICT(user_id) DO UPDATE SET state='pending'"""),
                     {"id": user_id})


def counts(user_id):
    with _engine().connect() as conn:
        rows = sum(conn.execute(text(
            f"SELECT count(*) FROM {table_name} WHERE {'id' if table_name == 'users' else 'user_id'}=:id"),
            {"id": user_id}).scalar() for table_name in TABLES)
        claims = conn.execute(text(
            "SELECT count(*) FROM qiuqiu_privacy_operations WHERE user_id=:id"),
            {"id": user_id}).scalar()
        state = conn.execute(text(
            "SELECT state FROM qiuqiu_privacy_tombstones WHERE user_id=:id"),
            {"id": user_id}).scalar()
    return rows, claims, state


async def redis_keys(user_id, purge=False):
    from .connectors import REDIS_URL
    from redis.asyncio import Redis
    patterns = (f"user_profiles::*::{user_id}", f"memobase:user_lock:*:{user_id}",
                f"memobase:user_buffer_queue:*:{user_id}")
    async with Redis.from_url(REDIS_URL, decode_responses=True,
                              socket_connect_timeout=5, socket_timeout=5) as client:
        count = 0
        for pattern in patterns:
            async for key in client.scan_iter(match=pattern, count=100):
                if purge:
                    await client.delete(key)
                else:
                    count += 1
        return count


@asynccontextmanager
async def exclusive(user_id, wait=False):
    lease = Lease(user_id, exclusive=True)
    try:
        await lease.open()
        deadline = asyncio.get_running_loop().time() + float(
            os.getenv("QIUQIU_PRIVACY_DRAIN_TIMEOUT", "75"))
        while not await lease.try_acquire():
            if not wait or asyncio.get_running_loop().time() >= deadline:
                yield None
                return
            await asyncio.sleep(0.05)
        yield lease
    finally:
        await _cleanup(lease)


async def purge(user_id):
    user_id = user_uuid(user_id)
    await _thread(lambda: mark_pending(user_id))
    async with exclusive(user_id, wait=True) as lease:
        if lease is None:
            raise Unavailable()
        _, claims, _ = await _thread(lambda: counts(user_id))
        if claims:
            raise Unavailable()
        def delete_rows():
            with _engine().begin() as conn:
                conn.execute(text("DELETE FROM users WHERE id=:id"), {"id": user_id})
        await _thread(delete_rows)
        await redis_keys(user_id, purge=True)
        rows, claims, _ = await _thread(lambda: counts(user_id))
        keys = await redis_keys(user_id)
        if rows or claims or keys:
            raise Unavailable()
        await _thread(lambda: lease.query("SELECT 1"))
        def complete():
            with _engine().begin() as conn:
                conn.execute(text("UPDATE qiuqiu_privacy_tombstones SET state='completed' WHERE user_id=:id"),
                             {"id": user_id})
        await _thread(complete)


async def attest(user_id):
    user_id = user_uuid(user_id)
    async with exclusive(user_id) as lease:
        rows, claims, state = await _thread(lambda: counts(user_id))
        keys = await redis_keys(user_id)
        in_flight = claims if lease is not None else max(1, claims)
        clean = state == "completed" and not (rows or in_flight or keys)
        return {"contract": CONTRACT, "user_id": user_id,
                "state": "completed" if clean else "pending",
                "fenced": state is not None, "in_flight": in_flight,
                "database_rows": rows, "redis_keys": keys}


async def delete_controller(user_id, project_id):
    from .models.utils import Promise
    try:
        await purge(user_id)
        return Promise.resolve(None)
    except (Unavailable, Fenced):
        raise Unavailable() from None
    except Exception:
        raise Unavailable() from None


async def delete_api(request, user_id):
    if not getattr(request.state, "is_memobase_root", False):
        return response(403, "Root privacy permission required")
    try:
        await purge(user_id)
        return response(200, "")
    except (Unavailable, Fenced, Exception):
        return response(503, "Erasure pending; retry after execution drain or controlled recovery")


async def attestation_api(request, user_id):
    if not getattr(request.state, "is_memobase_root", False):
        return response(403, "Root privacy permission required")
    try:
        return response(200, "", await attest(user_id))
    except (Unavailable, Fenced, Exception):
        return response(503, "Privacy verification unavailable")


async def runtime_api(request):
    if not getattr(request.state, "is_memobase_root", False):
        return response(403, "Root privacy permission required")
    return response(200, "", {"contract": CONTRACT, "owner_id": OWNER_ID})


def reclaim(owner_id, confirmed_stopped):
    if not confirmed_stopped:
        raise RuntimeError("Reclaim requires independently confirmed stopped runtime")
    owner_id = user_uuid(owner_id)
    with _engine().begin() as conn:
        result = conn.execute(text("DELETE FROM qiuqiu_privacy_operations WHERE owner_id=:id"),
                              {"id": owner_id})
        return result.rowcount


if __name__ == "__main__":
    import argparse
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)
    recover = sub.add_parser("reclaim")
    recover.add_argument("--owner", required=True)
    recover.add_argument("--confirmed-runtime-stopped", action="store_true")
    args = parser.parse_args()
    print({"reclaimed_operations": reclaim(args.owner, args.confirmed_runtime_stopped)})
