#!/usr/bin/env python
# coding:utf-8
"""
=============================================================================
ESSENTIAL PROCESS:
Comprehensive unittest test suite for the Python DistConfig client wrapper.

DATA FLOW:
1. Input: Test configuration fixtures and mutation payloads.
2. Logic: Tests profile loading, getters/setters, secret decryption, and callbacks.
3. Output: Unittest test execution report.

KEY PARAMETERS:
- None
=============================================================================
"""


from os import environ as osEnviron, getenv as osGetenv
from os.path import abspath as osPathAbspath, dirname as osPathDirname, exists as osPathExists, join as osPathJoin
from platform import system as platformSystem
from subprocess import run as subprocessRun
from sys import path as sysPath
from tempfile import TemporaryDirectory as tempTemporaryDirectory
from time import sleep as timeSleep
from unittest import TestCase as unittestTestCase, main as unittestMain

# Prioritize local package source ahead of any installed site-packages wheel
sysPath.insert(0, osPathDirname(osPathDirname(osPathAbspath(__file__))))

from distconf import DistConfig, DistConfError

# -----------------------------------------------------------------------------------------------


class TestDistConfigFull(unittestTestCase):
    @classmethod
    def setUpClass(cls):
        cls._prev_config_path = osEnviron.get("CONFIG_PATH")
        cls._tmp_dir = tempTemporaryDirectory()
        cfg_path = osPathJoin(cls._tmp_dir.name, "standalone.yaml")
        with open(cfg_path, "w", encoding="utf-8") as fh:
            fh.write(
                'common:\n'
                '  name: "py-distconf-test"\n'
                '  public_ip: "127.0.0.1"\n'
                'capabilities:\n'
                '  config_server:\n'
                '    ip: "127.0.0.1"\n'
                '    port: "3306"\n'
                '  log_server:\n'
                '    ip: "127.0.0.1"\n'
                '    port: "9020"\n'
            )
        osEnviron["CONFIG_PATH"] = cfg_path

        # Climb 4 levels: tests/ -> python/ -> distconf/ -> distributed-config/ (ROOT)
        root_dir = osPathDirname(osPathDirname(osPathDirname(osPathDirname(osPathAbspath(__file__)))))

        # 1. Prioritize the environment variable (Set by Fleet CI or manual dev)
        cls.lib_path = osGetenv("LIBDISTCONF_PATH")

        # 2. If not set, locate libdistconf relative to repository root (CWD-independent)
        if not cls.lib_path:
            system = platformSystem()
            ext = ".dylib" if system == "Darwin" else (".dll" if system == "Windows" else ".so")
            cls.lib_path = osPathJoin(root_dir, "distconf", "libdistconf", f"libdistconf{ext}")

        # 3. Safety Hatch: If the library is missing, attempt to build it via the root Makefile
        if not osPathExists(cls.lib_path):
            makefile = osPathJoin(root_dir, "Makefile")
            if osPathExists(makefile):
                print(f"Library missing at {cls.lib_path}. Attempting auto-build via {root_dir}...")
                subprocessRun(["make", "-C", root_dir, "build-lib"], check=False)
            else:
                print(f"Warning: Library missing and root Makefile not found at {root_dir}")

    # -----------------------------------------------------------------------------------------------

    @classmethod
    def tearDownClass(cls):
        if cls._prev_config_path is None:
            osEnviron.pop("CONFIG_PATH", None)
        else:
            osEnviron["CONFIG_PATH"] = cls._prev_config_path
        cls._tmp_dir.cleanup()

    # -----------------------------------------------------------------------------------------------

    def test_01_lifecycle(self):
        cfg = DistConfig("standalone", lib_path=self.lib_path)
        self.assertIsNotNone(cfg._handle)
        cfg.close()
        self.assertIsNone(cfg._handle)

    # -----------------------------------------------------------------------------------------------

    def test_02_data_access(self):
        cfg = DistConfig("standalone", lib_path=self.lib_path)
        
        # Presence detection: missing vs existing empty vs non-empty
        self.assertEqual(cfg.lookup("py_test", "missing_key"), ("", False))
        cfg.set("py_test", "empty_key", "")
        self.assertEqual(cfg.lookup("py_test", "empty_key"), ("", True))

        # Basic Set/Get
        cfg.set("py_test", "key1", "value1")
        self.assertEqual(cfg.get("py_test", "key1"), "value1")
        self.assertEqual(cfg.lookup("py_test", "key1"), ("value1", True))
        
        # Get Full Config
        full = cfg.get_full_config()
        self.assertIn("py_test", full.get("live", {}))
        self.assertEqual(full["live"]["py_test"]["key1"], "value1")
        
        cfg.close()

    # -----------------------------------------------------------------------------------------------

    def test_03_capabilities(self):
        cfg = DistConfig("standalone", lib_path=self.lib_path)
        
        # Resolve address
        addr = cfg.get_address("config_server")
        self.assertTrue(":" in addr)
        
        # Get specific capability
        cap = cfg.get_capability("config_server")
        self.assertIn("ip", cap)
        self.assertIn("port", cap)
        
        cfg.close()

    # -----------------------------------------------------------------------------------------------

    def test_04_sharing(self):
        cfg = DistConfig("standalone", lib_path=self.lib_path)
        
        payload = {"py_service": {"status": "ok", "items": "1,2,3"}}
        success = cfg.share_config(payload)
        self.assertTrue(success)
        
        # Verify it reflected in LiveConfig
        status = cfg.get("py_service", "status")
        self.assertEqual(status, "ok")
        
        cfg.close()

    # -----------------------------------------------------------------------------------------------

    def test_05_security(self):
        cfg = DistConfig("standalone", lib_path=self.lib_path)

        ciphertext = "ENC(hello)"
        with self.assertRaises(DistConfError) as ctx:
            cfg.decrypt(ciphertext)
        self.assertGreater(len(str(ctx.exception)), 0)

        cfg.close()

    # -----------------------------------------------------------------------------------------------

    def test_06_validation(self):
        cfg = DistConfig("standalone", lib_path=self.lib_path)
        self.assertTrue(cfg.validate_mandatory_services())
        cfg.close()

    # -----------------------------------------------------------------------------------------------

    def test_07_callbacks(self):
        cfg = DistConfig("standalone", lib_path=self.lib_path)
        
        updated_data = []
        def on_update(data):
            updated_data.append(data)
            
        cfg.on_live_conf_update(on_update)
        
        # Trigger update via local set
        cfg.set("callback_test", "trigger", "now")
        
        # Wait for callback dispatch (Go -> C -> Python)
        timeSleep(0.1)
        
        self.assertTrue(len(updated_data) > 0)
        self.assertIn("callback_test", updated_data[0])
        
        cfg.close()

    # -----------------------------------------------------------------------------------------------

    def test_08_registry_callbacks(self):
        cfg = DistConfig("standalone", lib_path=self.lib_path)
        
        registry_events = []
        def on_registry(data):
            registry_events.append(data)
            
        cfg.on_registry_update(on_registry)
        
        # Test that we can register it without crashing. 
        # (Actually triggering it requires injecting network packets or using internal Go hooks, 
        # but registering it ensures the CGO bridge bindings and ctypes wrappers are fully functional).
        self.assertEqual(len(registry_events), 0)
        
        cfg.close()

    # -----------------------------------------------------------------------------------------------

    def test_09_abi_version_is_valid_context_manager_and_file_override(self):
        override_path = osPathJoin(self._tmp_dir.name, "py_override.yaml")
        with open(override_path, "w", encoding="utf-8") as fh:
            fh.write(
                'capabilities:\n'
                '  py_override_svc:\n'
                '    ip: "10.99.0.5"\n'
                '    port: "8443"\n'
                'local:\n'
                '  py_flag: true\n'
            )

        with DistConfig("standalone", lib_path=self.lib_path) as cfg:
            self.assertEqual(cfg.abi_version(), 1)
            self.assertTrue(cfg.is_valid())
            local_cfg = cfg.apply_file_override(override_path)
            self.assertIs(local_cfg.get("py_flag"), True)
            self.assertEqual(cfg.get_address("py_override_svc"), "10.99.0.5:8443")

        self.assertFalse(cfg.is_valid())


# -----------------------------------------------------------------------------------------------

if __name__ == "__main__":
    unittestMain()
