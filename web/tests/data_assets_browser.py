"""Browser contract test. Start the Vite preview, then run:
python -m pip install playwright
python -m playwright install chromium
python tests/data_assets_browser.py http://127.0.0.1:4173

Set CHROME_EXECUTABLE to test an existing Chrome installation.
"""
import json
import os
import sys
import time
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import expect, sync_playwright


def column(id_, name, key=False):
    return dict(id=id_, columnName=name, effectiveText=name, sourceComment=name,
                version=1, isKey=key, dataType="VARCHAR2", mode="FOLLOW")


def link(id_, column_id, name, reverse=False):
    return dict(relationId=id_, columnId=column_id, name=name,
                direction="reverse" if reverse else "forward")


class OracleAPIFixture:
    """Serve the public JSON contract. No Oracle connection or production data."""
    def __init__(self):
        self.columns = [
            column("1", "ORDER_ID", True), column("2", "CUSTOMER_ID"),
            column("3", "CUSTOMER_ID", True), column("4", "REGION_ID"),
            column("5", "REGION_ID", True), column("6", "REGION_NAME"),
            column("7", "PARENT_REGION_ID"), column("8", "MANAGEMENT_ID"),
            column("9", "MANAGEMENT_ID", True),
        ]
        self.members = [
            dict(id=i, tableId=i, displayName=name, rowKey=["1"],displayColumns=["1","2"],browseEnabled=True, canBrowse=(i!="15"), sort=[], version=1)
            for i, name in [("11", "订单表"), ("12", "客户表"), ("13", "区域表"), ("14", "组织表"), ("15","门店表")]
        ]
        self.rows = {
            "O100": ("11", {"1":"O100", "2":"C07"}, [link("21","2","客户")]),
            "O126": ("11", {"1":"O126", "2":"C07"}, [link("21","2","客户")]),
            "C07": ("12", {"3":"C07", "4":"R03"}, [link("22","4","所属区域"),link("21","3","该客户的订单",True)]),
            "R03": ("13", {"5":"R03", "6":"华东", "7":"R01", "8":None}, [link("23","7","上级区域")]),
            "R01": ("13", {"5":"R01", "6":"全国", "7":None, "8":"A01"}, [link("24","8","管理组织")]),
            "A01": ("14", {"9":"A01"}, []),
        }
        self.tags = [dict(id="51", name="临时标签", parentId="0", sort=0, version=1)]
        self.sort_queries=[]
        self.column_queries=[]
        self.revoked = False
        self.metadata_only=False
        self.sorted_inputs = []
        self.conflict_once = True
        self.errors = []
        self.reviewed=False
        self.retried=False
        self.profile={"profileVersion":0,"enumValues":[]}

    def page(self, refs, kind="list", cursor=""):
        member_id, values, _ = self.rows[refs[0]]
        return dict(kind=kind, memberId=member_id, tableId=member_id, owner="RETAIL",
                    tableName=next(m["displayName"] for m in self.members if m["id"]==member_id),
                    columns=[c for c in self.columns if c["id"] in values],
                    nextCursor=cursor,
                    items=[dict(rowRef=r,values=self.rows[r][1],links=self.rows[r][2]) for r in refs])

    def respond(self, path, method, body, query):
        if path.endswith('/auth/me'):
            return dict(id=2, account="tester",nickname="测试",phone="",accountType="CONSOLE",status="ACTIVE",
                        mallScopeMode="ALL",roles=[],mallIds=[],permissions=["asset.read"] if self.metadata_only else ["asset.read","asset.admin","asset.manage","asset.records.read","asset.writeback"])
        if path.endswith('/auth/token/info'):
            now=int(time.time())
            return dict(user_id=2,token_type="refreshable",expire_time=now+3600,issued_time=now,ttl=3600)
        path=path.removeprefix("/api/v1/data-assets")
        if path=="/systems":
            return {"items":[dict(id="1",name="零售系统",systemCode="RETAIL",enabled=True,version=1)]}
        if path.endswith('/relations'):
            return {'items':[]}
        if path=="/systems/1/members/11/patch" and method=="POST":
            assert body["sort"]==[{"columnId":"2","direction":"DESC"}]
            self.members[0].update(sort=body["sort"])
            return self.members[0]
        if path=="/tables/11/columns":
            return {"items":self.columns[:2]}
        if path.endswith('/members'):
            return {"items":self.members}
        if path.endswith('/rows/search'):
            assert not self.metadata_only
            self.sorted_inputs.append(body.get("filters"))
            return self.page(["R03","R01"]) if "/members/13/" in path else self.page(["O100"])
        if path.endswith('/rows/detail'):
            return self.page([body['rowRef']],"record")
        if path.endswith('/follow'):
            key=(body['rowRef'],path.split('/')[-2],body['direction'])
            if key==("C07","21","reverse"):
                self.sort_queries.append((body.get("cursor"),body.get("sort")))
                return self.page(["O126"] if body.get('cursor') else ["O100"],cursor="" if body.get('cursor') else "page2")
            if key==("C07","22","forward") and self.revoked:
                raise PermissionError
            target={("O100","21","forward"):"C07",("C07","22","forward"):"R03",
                    ("R03","23","forward"):"R01",("R01","24","forward"):"A01"}[key]
            return self.page([target],"record")
        table=dict(id="13",scopeId="2",owner="RETAIL",tableName="REGIONS",version=1,tagVersion=1,
                   effectiveText="区域",sourceComment="区域",presence="PRESENT")
        if path=="/tables":
            return {"items":[table]}
        if path=="/scopes":
            return {"items":[dict(id="2",readDsId="20",owner="RETAIL",enabled=True,generation=5,
                                  lastSuccessAt=None,tableCount=4,columnCount=9)]}
        if path=="/tags" and method=="GET":
            return {"items": self.tags}
        if path=="/tags/51/delete" and method=="POST":
            assert body["id"]=="51" and body["version"]==1
            self.tags.clear()
            return {}
        if path=="/tables/13":
            return dict(table,businessCount=4,technicalCount=1,filledCount=3)
        if path=="/tables/13/columns":
            self.column_queries.append(query)
            second=query.get("cursor")==["next"]
            return dict(items=[self.columns[6] if second else self.columns[5]],total=2,generation=1,
                        nextCursor="" if second else "next")
        if path=="/tables/13/columns/6/profile/patch" and method=="POST":
            assert body["profileVersion"]==self.profile["profileVersion"]
            self.profile.update(body["changes"],profileVersion=1)
            return self.profile
        if path=="/tables/13/columns/6":
            return dict(self.columns[5],profile=self.profile,typeSpec="VARCHAR2(30 CHAR)",constraints=[{
                "name":"FK_AREA","type":"R","position":2,"parentOwner":"RETAIL","parentConstraint":"PK_AREA",
                "members":[{"position":1,"columnName":"ORG_ID"},{"position":2,"columnName":"REGION_ID"}],
                "parentMembers":[{"position":1,"columnName":"ORG_ID","tableName":"REGIONS","columnId":"80"},
                                 {"position":2,"columnName":"REGION_ID","tableName":"REGIONS","columnId":"81"}]}],
                indexes=[{"name":"IDX_AREA","members":[{"position":1,"columnName":"NAME","direction":"DESC","expression":"UPPER(NAME)"}]}],
                partitionKeys=[{"level":"PARTITION","position":1,"name":"REGION_ID"}])
        if path.startswith("/tables/13/columns/"):
            return next(c for c in self.columns if c["id"]==path.split("/")[-1])
        if path=="/tables/13/meanings/patch" and method=="POST":
            for item in body['items']:
                c=next(c for c in self.columns if c["id"]==item["id"])
                assert c["version"]==item["version"]
                if len(body["items"])>1 and self.conflict_once:
                    self.conflict_once=False
                    c.update(version=c["version"]+1,effectiveText="同事刚修改")
                    raise FileExistsError
            for item in body['items']:
                c=next(c for c in self.columns if c["id"]==item["id"])
                c.update(effectiveText=item["text"],mode="CUSTOM",version=c["version"]+1)
            return {}
        if path=="/writebacks/preview":
            return dict(previewToken="pv",items=[dict(path="RETAIL.REGIONS."+next(c["columnName"] for c in self.columns if c["id"]==t["id"]),itemId="item"+t["id"],
                oldText=next(c["sourceComment"] for c in self.columns if c["id"]==t["id"]),
                targetText=next(c["effectiveText"] for c in self.columns if c["id"]==t["id"]),
                writable=True) for t in body["items"]])
        if path=="/writebacks":
            assert body["previewToken"]=="pv" and body["itemIds"]==["item6","item7"]
            self.columns[5]["sourceComment"]=self.columns[5]["effectiveText"]
            return dict(runId="42")
        if path=="/runs/42":
            return dict(id="42",status="PARTIAL",kind="WRITEBACK")
        if path=="/runs/42/items":
            return dict(items=[dict(id="1",targetId="6",path="REGIONS.REGION_NAME",status="APPLIED",readbackText=self.columns[5]["sourceComment"]),
                               dict(id="2",targetId="7",path="REGIONS.PARENT_REGION_ID",status="CONFLICT",reason="源注释已更新"),
                               dict(id="3",targetId="11",path="REGIONS.AREA",status="FAILED",reason="连接不可用")])
        if path=="/runs/42/retry":
            assert body["itemIds"]==["3"] and body["requestKey"]
            self.retried=True
            return {"runId":"43"}
        if path=="/runs/43" or path=="/runs/45":
            return dict(id=path.split("/")[-1],status="SUCCEEDED")
        if path in ["/runs/43/items","/runs/44/items","/runs/45/items"]:
            return {"items":[]}
        if path=="/runs":
            return {"items":[dict(id="44",status="FAILED",kind="PULL",scopeId="2")]}
        if path=="/runs/44":
            return dict(id="44",status="FAILED",kind="PULL",scopeId="2",errorCode="EMPTY_REVIEW",errorMessage="范围待复核")
        if path=="/pull-runs":
            assert body["scopeId"]=="2" and body["confirmEmpty"] and body["requestKey"]
            self.reviewed=True
            return {"runId":"45"}
        raise KeyError(path)

    def route(self, route):
        url=urlsplit(route.request.url)
        try:
            data=self.respond(url.path,route.request.method,route.request.post_data_json or {},parse_qs(url.query))
            msg="成功"
            status=200
        except PermissionError:
            data,msg,status=None,"当前记录浏览未获授权",403
        except FileExistsError:
            data,msg,status=None,"字段释义已更新",409
        except Exception as e:
            self.errors.append(str(e))
            data,msg,status=None,str(e),500
        route.fulfill(status=status,content_type="application/json",
                      body=json.dumps(dict(code=0 if status==200 else 100000+status,msg=msg,data=data)))


def main():
    with sync_playwright() as p:
        browser=p.chromium.launch(executable_path=os.getenv("CHROME_EXECUTABLE"))
        page=browser.new_page(viewport={"width":1440,"height":980})
        page.set_default_timeout(8000)
        api=OracleAPIFixture()
        page.route("**/api/**",api.route)
        page.add_init_script("""localStorage.setItem('warehouse-token','test-user');
            localStorage.setItem('warehouse-token-expires-at', String(Date.now()+3600000));""")
        base=sys.argv[1].rstrip('/')
        page.goto(base+'/#asset_systems')
        button=lambda name:page.get_by_role('button',name=name,exact=True)
        def click(name): button(name).click()
        def open_orders():
            click("零售系统")
            page.get_by_role("row").filter(has_text="订单表").get_by_role("button",name="查看数据").click()
            click("O100")
        def edit(name,text,action):
            click(name+" 编辑含义")
            page.get_by_role("textbox",name="中文含义",exact=True).fill(text)
            click(action)
        click("零售系统")
        expect(page.get_by_role("row").filter(has_text="门店表").get_by_role("button",name="查看数据")).to_have_count(0)
        page.get_by_role("row").filter(has_text="订单表").get_by_role("button", name="配置").click()
        page.get_by_label("添加排序字段").select_option("2")
        page.get_by_label("第 1 项排序方向").select_option("DESC")
        click("保存配置")
        expect(page.get_by_role("dialog")).to_have_count(0)
        assert api.members[0]["sort"][0]["direction"]=="DESC"
        click("返回系统列表")
        open_orders()
        click("C07")
        click("R03")
        edit("REGION_NAME","销售区域名称","保存修改")
        expect(page.get_by_text('销售区域名称',exact=False).first).to_be_visible()
        assert api.columns[5]["sourceComment"]=="REGION_NAME"
        click("刷新记录")
        click("R01")
        expect(page.get_by_text('销售区域名称',exact=False).first).to_be_visible()
        click("A01")
        expect(page.locator("dd").filter(has_text="A01")).to_be_visible()
        for _ in range(3): click("返回上一级")
        click("该客户的订单")
        click("下一页")
        click("设置排序")
        page.get_by_label("添加排序字段").select_option("1")
        page.get_by_label("第 1 项排序方向").select_option("DESC")
        click("应用排序")
        expect(page.get_by_text("第 1 页",exact=True)).to_be_visible()
        click("下一页")
        click("O126")
        click("返回上一级")
        expect(page.get_by_text("第 2 页",exact=True)).to_be_visible()
        expect(page.locator('tr[aria-selected=true]')).to_contain_text("O126")
        assert api.sort_queries[-1]==("page2",[{"columnId":"1","direction":"DESC"}])
        click("返回上一级")
        api.revoked=True
        click("R03")
        expect(page.get_by_role('alert')).to_contain_text("权限")
        click("返回上一级")
        click("返回上一级")
        click("返回上一级")
        page.get_by_label("筛选字段").select_option("1")
        page.get_by_label("筛选值").fill("O100")
        click("查询")
        click("O100")
        click("返回上一级")
        expect(page.get_by_label("筛选值")).to_have_value("O100")
        assert api.sorted_inputs[-1]==[{"columnId":"1","value":"O100"}]
        page.goto(base+'/#asset_catalog')
        page.reload()
        click("REGIONS")
        expect(page.get_by_role("cell").filter(has_text="销售区域名称")).to_be_visible()
        expect(page.get_by_text("填报率 75.0%",exact=False)).to_be_visible()
        page.get_by_label("字段可见性").select_option("TECHNICAL")
        expect(button("REGION_NAME")).to_be_visible()
        assert api.column_queries[-1]["visibility"]==["TECHNICAL"]
        page.get_by_label("字段可见性").select_option("BUSINESS")
        click("REGION_NAME")
        page.get_by_text("物理属性与键",exact=True).click()
        for value in ["VARCHAR2(30 CHAR)","RETAIL.REGIONS.ORG_ID","RETAIL.REGIONS.REGION_ID","UPPER(NAME)","PARTITION · 第 1 列 · REGION_ID"]:
            expect(page.get_by_text(value,exact=False).last).to_be_visible()
        page.get_by_role("textbox",name="业务单位").fill("区")
        page.get_by_role("textbox",name="空值说明").fill("未划定区域")
        click("添加枚举项")
        page.get_by_label("代码1").fill("01")
        page.get_by_label("标签1").fill("国内")
        page.keyboard.press("Escape")
        click("下一页")
        click("上一页")
        click("REGION_NAME · 资料草稿")
        expect(page.get_by_role("textbox",name="业务单位")).to_have_value("区")
        click("保存业务资料")
        expect(button("REGION_NAME")).to_be_visible()
        assert api.profile["enumValues"][0]["code"]=="01"
        edit("REGION_NAME","销售区域名称（已复核）","保留草稿")
        click("下一页")
        edit("PARENT_REGION_ID","上级区域","保留草稿")
        click("保存修改（2）")
        click("保留草稿并采用最新版本")
        click("保存修改（2）")
        expect(button("保存修改（0）")).to_be_disabled()
        click("上一页")
        page.get_by_label("REGION_NAME 写回选项",exact=True).select_option("WRITE")
        click("下一页")
        page.get_by_label("PARENT_REGION_ID 写回选项",exact=True).select_option("WRITE")
        click("预览写回")
        expect(page.get_by_role("dialog")).to_contain_text("销售区域名称（已复核）")
        click("确认写回所选项")
        expect(page.get_by_text("部分成功",exact=True)).to_be_visible()
        expect(page.get_by_text("源注释已更新",exact=True)).to_be_visible()
        assert api.columns[5]["sourceComment"]=="销售区域名称（已复核）"
        assert api.columns[6]["sourceComment"]=="PARENT_REGION_ID"
        page.get_by_label("重试 REGIONS.AREA").check()
        click("重试所选失败项")
        expect(page.get_by_role("heading",name="任务 43")).to_be_visible()
        click("返回目录")
        click("同步与写回记录")
        click("任务 44 · PULL · FAILED")
        click("复核空范围")
        assert not api.reviewed
        click("已核实，发布空范围")
        expect(page.get_by_role("heading",name="任务 45")).to_be_visible()
        assert api.reviewed and api.retried
        page.get_by_label("采集范围",exact=True).select_option("2")
        expect(page.get_by_text("4 张表",exact=False)).to_contain_text("9 个字段")
        click("查看数据")
        expect(page.get_by_role("columnheader").filter(has_text="销售区域名称（已复核）")).to_be_visible()
        page.get_by_role("row").filter(has_text="全国").get_by_role("button",name="R01",exact=True).click()
        expect(page.locator("dd").filter(has_text="全国")).to_be_visible()
        page.goto(base+'/#asset_tags')
        click("删除")
        click("确认删除")
        expect(page.get_by_text("暂无标签",exact=True)).to_be_visible()
        assert not api.tags
        api.metadata_only=True
        page.goto(base+'/#asset_catalog')
        page.reload()
        expect(button("REGIONS")).to_be_visible()
        expect(button("查看数据")).to_have_count(0)
        click("REGIONS")
        expect(button("REGION_NAME 编辑含义")).to_have_count(0)
        assert not api.errors,api.errors
        browser.close()
        print("通过：四跳、反向第二页、筛选及选中行恢复、撤权、跨记录释义、冲突草稿、显式写回部分成功。")


if __name__=="__main__":
    main()
