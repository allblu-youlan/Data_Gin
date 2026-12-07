import copy
import unittest

from configure_retail import TABLES, configure


class FixtureAPI:
    def __init__(self):
        self.systems = []
        self.members = []
        self.relations = []
        self.calls = []
        self.tables = []
        self.columns = {}
        self.scope = {"id": "77", "enabled": True, "version": 1, "roles": [
            {"roleId": "6", "recordPolicy": {"members": {"84": {"columns": ["301"], "filters": [], "relations": []}}}},
            {"roleId": "7", "recordPolicy": {"members": {"99": {"columns": ["402"], "filters": [], "relations": []}}}},
        ]}
        for n, (key, (_, _, fields)) in enumerate(TABLES.items(), 1):
            self.tables.append({"id": str(n), "scopeId": "77", "tableName": "ASSET_DEMO_" + key})
            self.columns[f"/tables/{n}/columns"] = [
                {"id": str(n * 10 + i), "columnName": name} for i, name in enumerate(fields)
            ] + [{"id": "999", "columnName": "UNREVIEWED"}]

    def items(self, path, **params):
        return copy.deepcopy({
            "/scopes": [self.scope], "/systems": self.systems, "/systems/10/members": self.members,
            "/systems/10/relations": self.relations, "/tables": self.tables, **self.columns
        }[path])

    def request(self, path, method, body):
        self.calls.append((path, method))
        if path == "/scopes/77":
            assert body["version"] == self.scope["version"]
            self.scope.update(roles=body["roles"], version=body["version"] + 1)
            return self.scope
        items = {"/systems": self.systems, "/systems/10/members": self.members,
                 "/systems/10/relations": self.relations}[path]
        assert method == "POST"
        items.append(dict(body, id=str(10 + len(items)), version=1))
        return items[-1]


class ConfigureRetailTests(unittest.TestCase):
    def test_idempotent_and_preserves_grants(self):
        api = FixtureAPI()
        existing = copy.deepcopy(api.scope["roles"])
        self.assertEqual("10", configure(api, "77", "6"))
        self.assertEqual(4, len(api.members))
        self.assertEqual(4, len(api.relations))
        self.assertEqual([{"fromColumnId": "11", "toColumnId": "20"},
                          {"fromColumnId": "12", "toColumnId": "21"}], api.relations[0]["pairs"])
        self.assertEqual(existing[1], api.scope["roles"][1])
        policy = api.scope["roles"][0]["recordPolicy"]["members"]
        self.assertEqual(existing[0]["recordPolicy"]["members"]["84"], policy["84"])
        self.assertNotIn("999", policy["10"]["columns"])
        policy["10"]["filters"] = [{"columnId": "11", "value": "B"}]
        api.calls.clear()
        self.assertEqual("10", configure(api, "77", "6"))
        self.assertEqual([], api.calls)
        self.assertEqual("B", policy["10"]["filters"][0]["value"])

    def test_abort_before_changes_for_incomplete_scope(self):
        api = FixtureAPI()
        with self.assertRaises(ValueError):
            configure(api, "77", "55")
        api.tables.pop()
        with self.assertRaises(ValueError):
            configure(api, "77", "6")
        self.assertEqual([], api.calls)


if __name__ == "__main__":
    unittest.main()
