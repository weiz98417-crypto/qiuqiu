"""Task lifetime regressions; real PostgreSQL/Redis/HTTP gates are in the E2E."""
import asyncio
import unittest
from unittest.mock import patch
from uuid import uuid4

from memobase_server import privacy


class FakeLease:
    instances = []
    def __init__(self, user_id, exclusive=False):
        self.user_id = user_id
        self.task = asyncio.current_task()
        self.active = False
        self.closed = False
        self.checked = 0
        self.__class__.instances.append(self)
    async def open(self):
        pass
    async def try_acquire(self):
        self.active = True
        return True
    async def assert_allowed(self):
        self.checked += 1
        if not self.active:
            raise privacy.Unavailable()
    async def register(self):
        pass
    async def close(self):
        self.closed = True
        self.active = False


class LifetimeTests(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        FakeLease.instances = []
        self.subject = str(uuid4())

    async def test_nested_same_task_keeps_one_lease_until_outer_completion(self):
        with patch.object(privacy, "Lease", FakeLease):
            async with privacy.operation(self.subject):
                async with privacy.operation(self.subject):
                    self.assertEqual(len(FakeLease.instances), 1)
                self.assertFalse(FakeLease.instances[0].closed)
            self.assertTrue(FakeLease.instances[0].closed)

    async def test_inherited_context_does_not_let_background_outlive_parent_lease(self):
        started = asyncio.Event()
        release = asyncio.Event()
        async def child():
            async with privacy.operation(self.subject):
                started.set()
                await release.wait()
                await privacy.checkpoint()
        with patch.object(privacy, "Lease", FakeLease):
            async with privacy.operation(self.subject):
                task = asyncio.create_task(child())
                await started.wait()
                self.assertEqual(len(FakeLease.instances), 2)
            self.assertTrue(FakeLease.instances[0].closed)
            self.assertFalse(FakeLease.instances[1].closed)
            release.set()
            await task
            self.assertTrue(FakeLease.instances[1].closed)

    async def test_cancelled_work_releases_after_coroutine_finally(self):
        started = asyncio.Event()
        ended = asyncio.Event()
        async def work():
            async with privacy.operation(self.subject):
                try:
                    started.set()
                    await asyncio.Future()
                finally:
                    ended.set()
                    self.assertFalse(FakeLease.instances[0].closed)
        with patch.object(privacy, "Lease", FakeLease):
            task = asyncio.create_task(work())
            await started.wait()
            task.cancel()
            with self.assertRaises(asyncio.CancelledError):
                await task
            self.assertTrue(ended.is_set())
            self.assertTrue(FakeLease.instances[0].closed)

    async def test_cleanup_failure_still_discards_locked_connection(self):
        class Connection:
            driver_connection = None
            closed = False
            def cursor(self):
                raise RuntimeError("database disconnected")
            def invalidate(self):
                pass
            def close(self):
                self.closed = True
        class Engine:
            def begin(self):
                raise RuntimeError("cannot persist cleanup")
        lease = privacy.Lease(self.subject)
        conn = Connection()
        lease.conn = conn
        lease.active = True
        lease.claimed = True
        with patch.object(privacy, "_engine", return_value=Engine()):
            with self.assertRaises(RuntimeError):
                await lease.close()
        self.assertTrue(conn.closed)

    async def test_cleanup_storage_error_is_redacted_at_guard_boundary(self):
        class FailedCleanup:
            async def close(self):
                raise RuntimeError("private database parameters")
        with self.assertRaises(privacy.Unavailable) as error:
            await privacy._cleanup(FailedCleanup())
        self.assertEqual(str(error.exception), "")

    async def test_reclaim_requires_operator_stop_confirmation(self):
        with patch.object(privacy, "_engine") as database:
            with self.assertRaisesRegex(RuntimeError, "independently confirmed"):
                privacy.reclaim(str(uuid4()), False)
            database.assert_not_called()

    async def test_fence_error_cannot_be_swallowed_by_upstream_broad_handler(self):
        caught = False
        with self.assertRaises(privacy.Fenced):
            try:
                raise privacy.Fenced()
            except Exception:
                caught = True
        self.assertFalse(caught)


if __name__ == "__main__":
    unittest.main()
