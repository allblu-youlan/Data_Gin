#!/usr/bin/env python3
"""Configure the collected retail.sql fixture through the console API."""
import argparse
import copy
import json
import os
import sys
import urllib.error
import urllib.parse
import urllib.request


# Expose only these reviewed fixture columns, even if the source table has extras.
TABLES = {
    "ORDERS": ("订单表", ["ORDER_NO"], ["ORDER_NO", "ORG_ID", "CUSTOMER_ID", "PAY_AMOUNT"]),
    "CUSTOMERS": ("客户表", ["ORG_ID", "CUSTOMER_ID"], ["ORG_ID", "CUSTOMER_ID", "CUSTOMER_NAME", "REGION_ID"]),
    "REGIONS": ("区域表", ["REGION_ID"], ["REGION_ID", "PARENT_ID", "ORG_ID", "REGION_NAME"]),
    "ORGS": ("管理组织表", ["ORG_ID"], ["ORG_ID", "ORG_NAME"]),
}
RELATIONS = [
    ("客户", "客户的订单", "ORDERS", "CUSTOMERS", [("ORG_ID", "ORG_ID"), ("CUSTOMER_ID", "CUSTOMER_ID")]),
    ("所属区域", "区域的客户", "CUSTOMERS", "REGIONS", [("REGION_ID", "REGION_ID")]),
    ("上级区域", "下级区域", "REGIONS", "REGIONS", [("PARENT_ID", "REGION_ID")]),
    ("管理组织", "组织的区域", "REGIONS", "ORGS", [("ORG_ID", "ORG_ID")]),
]


class NoRedirects(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class Console:
    def __init__(self, url, token):
        self.base = url.rstrip("/") + "/api/v1/data-assets"
        self.token = token
        self.opener = urllib.request.build_opener(NoRedirects)

    def request(self, path, method="GET", body=None):
        data = json.dumps(body, ensure_ascii=False).encode() if body is not None else None
        req = urllib.request.Request(self.base + path, data, method=method,
                                     headers={"token": self.token, "Content-Type": "application/json"})
        try:
            with self.opener.open(req, timeout=30) as response:
                result = json.load(response)
        except urllib.error.HTTPError as err:
            try:
                reason = json.load(err)["msg"]
            except (KeyError, ValueError):
                reason = err.reason
            raise ValueError(f"{method} {path} HTTP {err.code} {reason}") from None
        if result.get("code") != 0:
            raise ValueError(f"{method} {path} {result.get('msg')}")
        return result["data"]

    def items(self, path, **params):
        params["limit"] = 200
        while True:
            result = self.request(path + "?" + urllib.parse.urlencode(params))
            yield from result["items"]
            if not result.get("nextCursor"):
                return
            params.update(cursor=result["nextCursor"], generation=result["generation"])


def only(matches, description):
    items = list(matches)
    if len(items) != 1:
        raise ValueError(f"{description} 需要唯一匹配，当前 {len(items)} 个")
    return items[0]


def upsert(api, path, existing, desired):
    if existing is None:
        return api.request(path, "POST", desired)
    if all(existing.get(k) == v for k, v in desired.items()):
        return existing
    return api.request(path + "/" + existing["id"], "PATCH", dict(desired, version=existing["version"]))


def configure(api, scope_id, role_id):
    def load_scope():
        scope = only((s for s in api.items("/scopes") if s["id"] == scope_id), "已授权采集范围")
        if not scope["enabled"]:
            raise ValueError("采集范围已停用")
        if "roles" not in scope:
            raise ValueError("需要当前范围的 asset.admin 配置权限")
        only((r for r in scope["roles"] if r["roleId"] == role_id), "范围已授权角色")
        return scope

    load_scope()
    tables, columns = {}, {}
    for key, (_, _, display) in TABLES.items():
        physical = "ASSET_DEMO_" + key
        row = only((t for t in api.items("/tables", q=physical, scopeId=scope_id, presence="PRESENT")
                    if t["tableName"] == physical and t["scopeId"] == scope_id), physical)
        tables[key] = row["id"]
        columns[key] = {c["columnName"]: c["id"] for c in api.items(f"/tables/{row['id']}/columns", presence="PRESENT")}
        missing = set(display) - columns[key].keys()
        if missing:
            raise ValueError(f"{physical} 缺少字段 {sorted(missing)}")

    code = "ASSET_DEMO_RETAIL_" + scope_id
    existing = next((s for s in api.items("/systems") if s["systemCode"] == code), None)
    system = upsert(api, "/systems", existing, dict(name="零售系统", systemCode=code, enabled=True))
    path = f"/systems/{system['id']}"
    current = {m["tableId"]: m for m in api.items(path + "/members")}
    members, policy = {}, {}
    for key, (name, keys, display) in TABLES.items():
        body = dict(tableId=tables[key], displayName=name, browseEnabled=True,
                    rowKey=[columns[key][k] for k in keys], displayColumns=[columns[key][k] for k in display])
        member = upsert(api, path + "/members", current.get(tables[key]), body)
        members[key] = member["id"]
        policy[member["id"]] = dict(columns=body["displayColumns"], relations=[], filters=[])

    relations = list(api.items(path + "/relations"))
    for name, reverse, origin, target, pairs in RELATIONS:
        body = dict(name=name, reverseName=reverse, fromMemberId=members[origin], toMemberId=members[target],
                    origin="MANUAL", status="ACTIVE",
                    pairs=[dict(fromColumnId=columns[origin][a], toColumnId=columns[target][b]) for a, b in pairs])
        matches = [r for r in relations if (r["fromMemberId"], r["toMemberId"], r["name"]) ==
                   (members[origin], members[target], name)]
        existing = only(matches, name) if matches else None
        rel = upsert(api, path + "/relations", existing, body)
        for member_id in {members[origin], members[target]}:
            policy[member_id]["relations"].append(rel["id"])

    # Fetch the latest version after configuration. A concurrent policy edit returns 409.
    scope = load_scope()
    roles = copy.deepcopy(scope["roles"])
    role = only((r for r in roles if r["roleId"] == role_id), "角色")
    current = role.get("recordPolicy")
    if current is None:
        role["recordPolicy"] = {"members": {}}
    elif isinstance(current, str):
        role["recordPolicy"] = json.loads(current)
    saved = role["recordPolicy"]["members"]
    for member_id, grant in policy.items():
        prior = saved.get(member_id, {})
        # Preserve any existing restrictions and grants, including unrelated links.
        prior.update(columns=list(dict.fromkeys(prior.get("columns", []) + grant["columns"])),
                     relations=list(dict.fromkeys(prior.get("relations", []) + grant["relations"])))
        prior.setdefault("filters", [])
        saved[member_id] = prior
    if roles != scope["roles"]:
        api.request("/scopes/" + scope_id, "PATCH", dict(version=scope["version"], roles=roles))
    return system["id"]


def main():
    ap = argparse.ArgumentParser(description="配置 retail.sql 测试样本的零售系统，身份令牌读取 ASSET_CONSOLE_TOKEN")
    ap.add_argument("--base-url", required=True, help="控制台服务地址，例如 http://localhost:8080")
    ap.add_argument("--scope-id", required=True, help="已成功采集 retail.sql 的范围 ID")
    ap.add_argument("--role-id", required=True, help="此范围已授权的角色 ID")
    args = ap.parse_args()
    token = os.getenv("ASSET_CONSOLE_TOKEN")
    if not token:
        ap.error("请设置 ASSET_CONSOLE_TOKEN")
    try:
        system = configure(Console(args.base_url, token), args.scope_id, args.role_id)
    except (ValueError, KeyError, OSError) as err:
        sys.exit(str(err))
    print(f"零售系统 {system} 配置完成。进入 数据资产 → 业务系统 → 零售系统 → 订单表，筛选 ORDER_NO=O100。")


if __name__ == "__main__":
    main()
