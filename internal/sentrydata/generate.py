import ast
import asyncio
import functools
import io
import json
import pathlib
import tomllib
import zipfile
from collections import OrderedDict
from collections.abc import Awaitable, Callable, Mapping, Sequence
from typing import Any, Generic, NamedTuple, TypeVar

import httpx2

REPO = "getsentry/sentry"
BRANCH = "master"

ROOT = pathlib.Path(__file__).parent.resolve()
OUTPUT_FILE = (ROOT / "sentrydata.gen.go").resolve()


class FileData(NamedTuple):
    github_url: str
    tree: ast.Module


DataT = TypeVar("DataT", list[str], OrderedDict[str, str])
GetFileDataCallable = Callable[[str], Awaitable[FileData]]


class Variable(NamedTuple, Generic[DataT]):
    github_url: str
    data: DataT

    @staticmethod
    def to_go_type(value: Any) -> str:
        match value:
            case str():
                return "string"
            case int():
                return "int64"
            case bool():
                return "bool"
            case _:
                raise ValueError(f"Value type {type(value)} is not supported")

    @property
    def go_key_type(self) -> str:
        assert isinstance(self.data, Mapping), f"Data {self.data} is not a Mapping"
        go_types = {self.to_go_type(v) for v in self.data}
        assert len(go_types) == 1, f"Key types must be the same, got {go_types}"
        return next(iter(go_types))

    @property
    def go_value_type(self) -> str:
        values = self.data.values() if isinstance(self.data, Mapping) else self.data
        go_types = {self.to_go_type(v) for v in values}
        assert len(go_types) == 1, f"Value types must be the same, got {go_types}"
        return next(iter(go_types))


async def get_file_data(client: httpx2.AsyncClient, path: str) -> FileData:
    url = f"https://raw.githubusercontent.com/{REPO}/refs/heads/{BRANCH}/{path}"
    r = await client.get(url)
    r.raise_for_status()
    tree = ast.parse(r.text)
    return FileData(
        github_url=f"https://github.com/{REPO}/blob/{BRANCH}/{path}",
        tree=tree,
    )


async def parse_constants(
    get_file_data: GetFileDataCallable,
) -> dict[str, Variable[Any]]:
    import logging

    data = await get_file_data("src/sentry/constants.py")
    out: dict[str, Variable[Any]] = {}
    for node in ast.walk(data.tree):
        match node:
            case ast.AnnAssign(
                target=ast.Name(id="LOG_LEVELS"),
                value=ast.Dict(keys=keys, values=values),
            ):
                out["LogLevels"] = Variable(
                    github_url=data.github_url,
                    data=[],
                )
                out["LogLevelNameToId"] = Variable(
                    github_url=data.github_url,
                    data=OrderedDict(),
                )
                out["LogLevelIdToName"] = Variable(
                    github_url=data.github_url,
                    data=OrderedDict(),
                )
                for key, value in zip(keys, values):
                    assert isinstance(key, ast.Attribute)
                    assert isinstance(value, ast.Constant)
                    log_level_id = str(getattr(logging, key.attr))
                    out["LogLevels"].data.append(value.value)
                    out["LogLevelNameToId"].data[value.value] = log_level_id
                    out["LogLevelIdToName"].data[log_level_id] = value.value
            case _:
                pass
    return out


async def parse_issues_grouptype(
    get_file_data: GetFileDataCallable,
) -> dict[str, Variable[Any]]:
    data = await get_file_data("src/sentry/issues/grouptype.py")
    out: dict[str, Variable[Any]] = {}
    for node in ast.walk(data.tree):
        match node:
            case ast.ClassDef(name="GroupCategory", body=body):
                out["IssueGroupCategories"] = Variable(
                    github_url=data.github_url,
                    data=[],
                )
                out["IssueGroupCategoryNameToId"] = Variable(
                    github_url=data.github_url,
                    data=OrderedDict(),
                )
                out["IssueGroupCategoryIdToName"] = Variable(
                    github_url=data.github_url,
                    data=OrderedDict(),
                )
                for node in body:
                    match node:
                        case ast.Assign(
                            targets=[ast.Name(id=id)],
                            value=ast.Constant(value=value),
                        ) if id.isupper():
                            name = id.replace("_", " ").title().replace(" ", "_")
                            out["IssueGroupCategories"].data.append(name)
                            out["IssueGroupCategoryNameToId"].data[name] = str(value)
                            out["IssueGroupCategoryIdToName"].data[str(value)] = name
                        case _:
                            pass
            case _:
                pass
    return out


def literal_values(tree: ast.Module, name: str, field: str | None = None) -> list[Any]:
    """Values of the first `Literal[...]` in `Class.field`, or in the module-level alias `name` when field is None."""
    exprs: list[ast.expr] = []
    for node in tree.body:
        match node:
            case ast.AnnAssign(target=ast.Name(id=id), value=value) if (
                field is None and id == name and value is not None
            ):
                exprs.append(value)
            case ast.ClassDef(name=cls, body=body) if field is not None and cls == name:
                exprs.extend(
                    stmt.annotation
                    for stmt in body
                    if isinstance(stmt, ast.AnnAssign)
                    and isinstance(stmt.target, ast.Name)
                    and stmt.target.id == field
                )
            case _:
                pass
    for expr in exprs:
        for sub in ast.walk(expr):
            if isinstance(sub, ast.Subscript) and getattr(sub.value, "id", "") == "Literal":
                elts = sub.slice.elts if isinstance(sub.slice, ast.Tuple) else [sub.slice]
                return [e.value for e in elts if isinstance(e, ast.Constant)]
    raise ValueError(f"Literal {name}{'.' + field if field else ''} not found")


async def parse_generated_schema_types(
    get_file_data: GetFileDataCallable,
) -> dict[str, Variable[Any]]:
    data = await get_file_data(
        "src/sentry/workflow_engine/generated_schema_types.py"
    )
    fields = {
        "EventAttributes": ("EventAttributeComparison", "attribute"),
        "AlertRuleSensitivities": ("AnomalyDetectionComparison", "sensitivity"),
        "EventFrequencyStandardIntervals": ("EventFrequencyCountComparison", "interval"),
        "EventFrequencyComparisonIntervals": (
            "EventFrequencyPercentComparison",
            "comparison_interval",
        ),
        "SeerActivityTriggerStages": ("SeerActivityTriggerComparison", None),
    }
    return {
        name: Variable(
            github_url=data.github_url, data=literal_values(data.tree, cls, field)
        )
        for name, (cls, field) in fields.items()
    }


async def parse_rules_match(
    get_file_data: GetFileDataCallable,
) -> dict[str, Variable[Any]]:
    data = await get_file_data(
        "src/sentry/workflow_engine/handlers/condition/utils/match.py"
    )
    out: dict[str, Variable[Any]] = {}
    for node in ast.walk(data.tree):
        match node:
            case ast.ClassDef(name="MatchType", body=body):
                out["MatchTypes"] = Variable(
                    github_url=data.github_url,
                    data=[],
                )
                out["MatchTypeIds"] = Variable(
                    github_url=data.github_url,
                    data=[],
                )
                out["MatchTypeNameToId"] = Variable(
                    github_url=data.github_url,
                    data=OrderedDict(),
                )
                out["MatchTypeIdToName"] = Variable(
                    github_url=data.github_url,
                    data=OrderedDict(),
                )
                for node in body:
                    match node:
                        case ast.Assign(
                            targets=[ast.Name(id=id)],
                            value=ast.Constant(value=value),
                        ) if id.isupper():
                            out["MatchTypes"].data.append(id)
                            out["MatchTypeIds"].data.append(value)
                            out["MatchTypeNameToId"].data[id] = value
                            out["MatchTypeIdToName"].data[value] = id
                        case _:
                            pass
            case ast.Assign(
                targets=[ast.Name(id="LEVEL_MATCH_CHOICES")],
                value=ast.Dict(keys=keys),
            ):
                out["LevelMatchTypes"] = Variable(
                    github_url=data.github_url,
                    data=[],
                )
                for key in keys:
                    assert isinstance(key, ast.Attribute)
                    out["LevelMatchTypes"].data.append(key.attr)
            case _:
                pass
    return out


async def parse_models_dashboard_widget(
    get_file_data: GetFileDataCallable,
) -> dict[str, Variable[Any]]:
    def extract_types(classdef: ast.ClassDef) -> list[str]:
        out: list[str] = []
        for node in classdef.body:
            match node:
                case ast.Assign(
                    targets=[ast.Name(id="TYPES")],
                    value=ast.List(elts=elts),
                ):
                    for elt in elts:
                        match elt:
                            case ast.Tuple(
                                elts=[ast.Name(id=id), ast.Constant(value=value)]
                            ) if id.isupper():
                                out.append(value)
                            case _:
                                pass
                case _:
                    pass
        return out

    data = await get_file_data("src/sentry/models/dashboard_widget.py")
    out: dict[str, Variable[Any]] = {}
    for node in ast.walk(data.tree):
        match node:
            case ast.ClassDef(name=name):
                types = extract_types(node)
                if types:
                    out[name] = Variable(
                        github_url=data.github_url,
                        data=types,
                    )
            case _:
                pass
    return out


async def parse_models_project(
    get_file_data: GetFileDataCallable,
) -> dict[str, Variable[Any]]:
    data = await get_file_data("src/sentry/models/project.py")
    out: dict[str, Variable[Any]] = {}
    for node in ast.walk(data.tree):
        match node:
            case ast.Assign(
                targets=[ast.Name(id="GETTING_STARTED_DOCS_PLATFORMS")],
                value=ast.List(elts=elts),
            ):
                out["Platforms"] = Variable(
                    github_url=data.github_url,
                    data=["other"],
                )
                for elt in elts:
                    assert isinstance(elt, ast.Constant)
                    out["Platforms"].data.append(elt.value)
            case _:
                pass
    return out


async def parse_intervals(
    get_file_data: GetFileDataCallable,
) -> dict[str, Variable[Any]]:
    data = await get_file_data("src/sentry/monitors/validators.py")
    out: dict[str, Variable[Any]] = {}
    for node in ast.walk(data.tree):
        match node:
            case ast.Assign(
                targets=[ast.Name(id="INTERVAL_NAMES")],
                value=ast.Tuple(elts=elts),
            ):
                result: list[str] = []
                for elt in elts:
                    match elt:
                        case ast.Constant(value=value):
                            result.append(value)
                        case _:
                            pass
                out["Intervals"] = Variable(github_url=data.github_url, data=result)
            case _:
                pass
    return out


async def get_timezones(client: httpx2.AsyncClient) -> dict[str, Variable[Any]]:
    # Sentry's AVAILABLE_TIMEZONES is zoneinfo.available_timezones() - {"Factory"}, backed by the
    # tzdata package version locked in its uv.lock. Read that exact version's zone list from PyPI
    # so the result doesn't depend on this machine's system tzdata.
    lock_url = f"https://raw.githubusercontent.com/{REPO}/refs/heads/{BRANCH}/uv.lock"
    lock_resp = await client.get(lock_url)
    lock_resp.raise_for_status()
    versions = [
        p["version"]
        for p in tomllib.loads(lock_resp.text)["package"]
        if p["name"] == "tzdata"
    ]
    assert len(versions) == 1, f"expected one tzdata in uv.lock, got {versions}"
    version = versions[0]

    meta_resp = await client.get(f"https://pypi.org/pypi/tzdata/{version}/json")
    meta_resp.raise_for_status()
    wheel_url = next(
        u["url"] for u in meta_resp.json()["urls"] if u["filename"].endswith(".whl")
    )
    wheel_resp = await client.get(wheel_url, follow_redirects=True)
    wheel_resp.raise_for_status()
    with zipfile.ZipFile(io.BytesIO(wheel_resp.content)) as wheel:
        zones = wheel.read("tzdata/zones").decode().split()

    return {
        "Timezones": Variable(
            github_url=f"https://github.com/{REPO}/blob/{BRANCH}/src/sentry/utils/dates.py",
            data=sorted(set(zones) - {"Factory"}),
        )
    }


async def parse_alert_rule_models(
    get_file_data: GetFileDataCallable,
) -> dict[str, Variable[Any]]:
    data = await get_file_data("src/sentry/incidents/models/alert_rule.py")
    out: dict[str, Variable[Any]] = {
        "AlertRuleDetectionTypes": Variable(github_url=data.github_url, data=[]),
        "AlertRuleThresholdTypes": Variable(github_url=data.github_url, data=[]),
        "AlertRuleThresholdTypeNameToId": Variable(github_url=data.github_url, data={}),
        "AlertRuleThresholdTypeIdToName": Variable(github_url=data.github_url, data={}),
    }
    for node in ast.walk(data.tree):
        match node:
            case ast.ClassDef(name="AlertRuleDetectionType", body=elts):
                for elt in elts:
                    match elt:
                        case ast.Assign(
                            targets=[ast.Name(id=id)],
                            value=ast.Tuple(elts=[ast.Constant(value=value), _]),
                        ) if id.isupper():
                            out["AlertRuleDetectionTypes"].data.append(value)
                        case _:
                            pass
            case ast.ClassDef(name="AlertRuleThresholdType", body=elts):
                for elt in elts:
                    match elt:
                        case ast.Assign(
                            targets=[ast.Name(id=id)],
                            value=ast.Constant(value=value),
                        ) if id.isupper():
                            out["AlertRuleThresholdTypes"].data.append(id.lower())
                            out["AlertRuleThresholdTypeNameToId"].data[id.lower()] = (
                                value
                            )
                            out["AlertRuleThresholdTypeIdToName"].data[value] = (
                                id.lower()
                            )
                        case _:
                            pass
            case _:
                pass
    return out


async def parse_uptime_models(
    get_file_data: GetFileDataCallable,
) -> dict[str, Variable[Any]]:
    data = await get_file_data("src/sentry/uptime/models.py")
    out: dict[str, Variable[Any]] = {
        "UptimeSubscriptionSupportedHttpMethods": Variable(
            github_url=data.github_url,
            data=[],
        ),
        "UptimeSubscriptionIntervalSeconds": Variable(
            github_url=data.github_url,
            data=[],
        ),
    }
    for node in ast.walk(data.tree):
        match node:
            case ast.ClassDef(
                name="UptimeSubscription",
                body=body,
            ):
                for body_node in body:
                    match body_node:
                        case ast.ClassDef(name="SupportedHTTPMethods", body=elts):
                            for elt in elts:
                                match elt:
                                    case ast.Assign(
                                        value=ast.Tuple(
                                            elts=[ast.Constant(value=value), _]
                                        )
                                    ):
                                        out[
                                            "UptimeSubscriptionSupportedHttpMethods"
                                        ].data.append(value)
                                    case _:
                                        pass
                        case ast.ClassDef(name="IntervalSeconds", body=elts):
                            for elt in elts:
                                match elt:
                                    case ast.Assign(
                                        value=ast.Tuple(
                                            elts=[ast.Constant(value=value), _]
                                        )
                                    ):
                                        out[
                                            "UptimeSubscriptionIntervalSeconds"
                                        ].data.append(value)
                                    case _:
                                        pass
                        case _:
                            pass
            case _:
                pass
    return out


async def parse_uptime_types(
    get_file_data: GetFileDataCallable,
) -> dict[str, Variable[Any]]:
    data = await get_file_data("src/sentry/uptime/types.py")
    out: dict[str, Variable[Any]] = {}
    for node in ast.walk(data.tree):
        match node:
            case ast.ClassDef(
                name="UptimeMonitorMode",
                body=elts,
            ):
                out["UptimeMonitorModes"] = Variable(
                    github_url=data.github_url,
                    data=[],
                )
                out["UptimeMonitorModeNameToId"] = Variable(
                    github_url=data.github_url,
                    data=OrderedDict(),
                )
                out["UptimeMonitorModeIdToName"] = Variable(
                    github_url=data.github_url,
                    data=OrderedDict(),
                )
                for elt in elts:
                    match elt:
                        case ast.Assign(
                            targets=[ast.Name(id=id)],
                            value=ast.Constant(value=value),
                        ) if id.isupper():
                            out["UptimeMonitorModes"].data.append(id)
                            out["UptimeMonitorModeNameToId"].data[id] = value
                            out["UptimeMonitorModeIdToName"].data[value] = id
                        case _:
                            pass
            case _:
                pass
    return out


async def parse_snuba_models(
    get_file_data: GetFileDataCallable,
) -> dict[str, Variable[Any]]:
    data = await get_file_data("src/sentry/snuba/models.py")
    out: dict[str, Variable[Any]] = {
        "SnubaQueryTypes": Variable(github_url=data.github_url, data=[]),
        "SnubaQueryTypeNameToId": Variable(github_url=data.github_url, data={}),
        "SnubaQueryTypeIdToName": Variable(github_url=data.github_url, data={}),
        "SnubaExtrapolationModes": Variable(github_url=data.github_url, data=[]),
        "SnubaQueryEventTypes": Variable(github_url=data.github_url, data=[]),
        "SnubaQueryEventTypeNameToId": Variable(github_url=data.github_url, data={}),
        "SnubaQueryEventTypeIdToName": Variable(github_url=data.github_url, data={}),
    }
    for node in ast.walk(data.tree):
        match node:
            case ast.ClassDef(name="SnubaQuery", body=elts):
                for elt in elts:
                    match elt:
                        case ast.ClassDef(name="Type", body=type_elts):
                            for elt in type_elts:
                                match elt:
                                    case ast.Assign(
                                        targets=[ast.Name(id=id)],
                                        value=ast.Constant(value=value),
                                    ) if id.isupper():
                                        out["SnubaQueryTypes"].data.append(id.lower())
                                        out["SnubaQueryTypeNameToId"].data[
                                            id.lower()
                                        ] = value
                                        out["SnubaQueryTypeIdToName"].data[value] = (
                                            id.lower()
                                        )
                        case _:
                            pass
            case ast.ClassDef(name="SnubaQueryEventType", body=elts):
                for elt in elts:
                    match elt:
                        case ast.ClassDef(name="EventType", body=type_elts):
                            for elt in type_elts:
                                match elt:
                                    case ast.Assign(
                                        targets=[ast.Name(id=id)],
                                        value=ast.Constant(value=value),
                                    ) if id.isupper():
                                        out["SnubaQueryEventTypes"].data.append(
                                            id.lower()
                                        )
                                        out["SnubaQueryEventTypeNameToId"].data[
                                            id.lower()
                                        ] = value
                                        out["SnubaQueryEventTypeIdToName"].data[
                                            value
                                        ] = id.lower()
                        case _:
                            pass
            case ast.ClassDef(name="ExtrapolationMode", body=elts):
                for elt in elts:
                    match elt:
                        case ast.Assign(targets=[ast.Name(id=id)]) if id.isupper():
                            out["SnubaExtrapolationModes"].data.append(id.lower())
                        case _:
                            pass
            case _:
                pass
    return out


async def parse_snuba_datasets(
    get_file_data: GetFileDataCallable,
) -> dict[str, Variable[Any]]:
    data = await get_file_data("src/sentry/snuba/dataset.py")
    out: dict[str, Variable[Any]] = {}
    for node in ast.walk(data.tree):
        match node:
            case ast.ClassDef(
                name="Dataset",
                body=elts,
            ):
                result: list[str] = []
                for elt in elts:
                    match elt:
                        case ast.Assign(value=ast.Constant(value=value)):
                            result.append(value)
                        case _:
                            pass
                out["SnubaDatasets"] = Variable(github_url=data.github_url, data=result)
            case _:
                pass
    return out


async def parse_data_condition_types(
    get_file_data: GetFileDataCallable,
) -> dict[str, Variable[Any]]:
    data = await get_file_data("src/sentry/workflow_engine/models/data_condition.py")
    out: dict[str, Variable[Any]] = {
        "DataConditionTypes": Variable(github_url=data.github_url, data=[]),
    }
    condition_types: dict[str, str] = {}

    for node in ast.walk(data.tree):
        match node:
            case ast.ClassDef(
                name="Condition",
                body=elts,
            ):
                for elt in elts:
                    match elt:
                        case ast.Assign(
                            targets=[ast.Name(id=key)],
                            value=ast.Constant(value=value),
                        ):
                            out["DataConditionTypes"].data.append(value)
                            condition_types[key] = value
                        case _:
                            pass
            case _:
                pass
    return out


async def parse_data_condition_group_types(
    get_file_data: GetFileDataCallable,
) -> dict[str, Variable[Any]]:
    data = await get_file_data(
        "src/sentry/workflow_engine/models/data_condition_group.py"
    )
    out: dict[str, Variable[Any]] = {}
    for node in ast.walk(data.tree):
        match node:
            case ast.ClassDef(
                name="DataConditionGroup",
                body=body,
            ):
                result: list[str] = []
                for body_node in body:
                    match body_node:
                        case ast.ClassDef(name="Type", body=elts):
                            for elt in elts:
                                match elt:
                                    case ast.Assign(value=ast.Constant(value=value)):
                                        result.append(value)
                                    case _:
                                        pass
                        case _:
                            pass
                out["DataConditionGroupTypes"] = Variable(
                    github_url=data.github_url, data=result
                )
            case _:
                pass
    return out


async def parse_event_frequency(
    get_file_data: GetFileDataCallable,
) -> dict[str, Variable[Any]]:
    data = await get_file_data(
        "src/sentry/workflow_engine/handlers/condition/utils/event_frequency.py"
    )
    out: dict[str, Variable[Any]] = {}
    interval_vars = {
        "PERCENT_INTERVALS": "EventFrequencyPercentIntervals",
    }
    for node in ast.walk(data.tree):
        match node:
            case ast.AnnAssign(
                target=ast.Name(id=name),
                value=ast.Dict(keys=keys),
            ) if name in interval_vars:
                result_intervals: list[str] = []
                for key in keys:
                    assert isinstance(key, ast.Constant)
                    result_intervals.append(key.value)
                out[interval_vars[name]] = Variable(
                    github_url=data.github_url, data=result_intervals
                )
            case _:
                pass
    return out


async def parse_external_actor_providers(
    get_file_data: GetFileDataCallable,
) -> dict[str, Variable[Any]]:
    types_data, actor_data = await asyncio.gather(
        get_file_data("src/sentry/integrations/types.py"),
        get_file_data("src/sentry/integrations/api/bases/external_actor.py"),
    )

    def class_values(name: str) -> dict[str, ast.expr]:
        for node in ast.walk(types_data.tree):
            if isinstance(node, ast.ClassDef) and node.name == name:
                return {
                    stmt.targets[0].id: stmt.value
                    for stmt in node.body
                    if isinstance(stmt, ast.Assign)
                    and isinstance(stmt.targets[0], ast.Name)
                }
        raise ValueError(f"Class {name} not found")

    slugs = class_values("IntegrationProviderSlug")

    def resolve(value: ast.expr) -> str:
        match value:
            case ast.Constant(value=str() as v):
                return v
            case ast.Attribute(value=ast.Name(id="IntegrationProviderSlug"), attr=attr):
                return resolve(slugs[attr])
            case _:
                raise ValueError(f"Unsupported value {ast.dump(value)}")

    enum_values = {k: resolve(v) for k, v in class_values("ExternalProviderEnum").items()}

    # EXTERNAL_PROVIDERS maps ExternalProviders.X to ExternalProviderEnum.Y.value.
    names: dict[str, str] = {}
    for node in ast.walk(types_data.tree):
        match node:
            case ast.Assign(
                targets=[ast.Name(id="EXTERNAL_PROVIDERS")],
                value=ast.Dict(keys=keys, values=values),
            ):
                for key, value in zip(keys, values):
                    match key, value:
                        case (
                            ast.Attribute(value=ast.Name(id="ExternalProviders"), attr=k),
                            ast.Attribute(
                                value=ast.Attribute(
                                    value=ast.Name(id="ExternalProviderEnum"), attr=v
                                ),
                                attr="value",
                            ),
                        ):
                            names[k] = enum_values[v]
                        case _:
                            raise ValueError(f"Unsupported entry {ast.dump(key)}")
            case _:
                pass

    out: dict[str, Variable[Any]] = {}
    for node in ast.walk(actor_data.tree):
        match node:
            case ast.Assign(
                targets=[ast.Name(id="AVAILABLE_PROVIDERS")],
                value=ast.Set(elts=elts),
            ):
                result: list[str] = []
                for elt in elts:
                    assert isinstance(elt, ast.Attribute)
                    result.append(names[elt.attr])
                out["ExternalActorProviders"] = Variable(
                    github_url=actor_data.github_url, data=result
                )
            case _:
                pass
    assert out, "AVAILABLE_PROVIDERS not found"
    return out


async def generate_and_format_code(variables: dict[str, Variable[Any]]) -> bytes:
    lines = ["package sentrydata", ""]

    for key, value in variables.items():
        if value.github_url:
            lines.append(f"// {value.github_url}")

        if isinstance(value.data, Mapping):
            lines.append(f"var {key} = map[{value.go_key_type}]{value.go_value_type}{{")
            for k, v in value.data.items():
                lines.append(f"\t{json.dumps(k)}: {json.dumps(v)},")
            lines.append("}")
        elif isinstance(value.data, Sequence):
            lines.append(f"var {key} = []{value.go_value_type}{{")
            for v in value.data:
                lines.append(f"\t{json.dumps(v)},")
            lines.append("}")
        else:
            raise TypeError(f"Unsupported type for {key}: {type(value.data)}")

        lines.append("")

    unformatted_code = "\n".join(lines)

    gofmt_proc = await asyncio.create_subprocess_exec(
        "gofmt",
        stdin=asyncio.subprocess.PIPE,
        stdout=asyncio.subprocess.PIPE,
        stderr=asyncio.subprocess.PIPE,
    )

    formatted_code, stderr = await gofmt_proc.communicate(
        input=unformatted_code.encode()
    )

    if gofmt_proc.returncode != 0:
        raise RuntimeError(f"gofmt failed:\n{stderr.decode()}")

    return formatted_code


async def main() -> None:
    async with httpx2.AsyncClient(
        headers={"User-Agent": "terraform-provider-sentry-data-generator/dev"}
    ) as client:
        _get_file_data = functools.partial(get_file_data, client)

        results = await asyncio.gather(
            parse_constants(get_file_data=_get_file_data),
            parse_issues_grouptype(get_file_data=_get_file_data),
            parse_generated_schema_types(get_file_data=_get_file_data),
            parse_rules_match(get_file_data=_get_file_data),
            parse_models_dashboard_widget(get_file_data=_get_file_data),
            parse_models_project(get_file_data=_get_file_data),
            parse_intervals(get_file_data=_get_file_data),
            get_timezones(client),
            parse_alert_rule_models(get_file_data=_get_file_data),
            parse_uptime_models(get_file_data=_get_file_data),
            parse_uptime_types(get_file_data=_get_file_data),
            parse_snuba_models(get_file_data=_get_file_data),
            parse_snuba_datasets(get_file_data=_get_file_data),
            parse_data_condition_types(get_file_data=_get_file_data),
            parse_data_condition_group_types(get_file_data=_get_file_data),
            parse_event_frequency(get_file_data=_get_file_data),
            parse_external_actor_providers(get_file_data=_get_file_data),
        )

    variables: OrderedDict[str, Variable[Any]] = OrderedDict()
    for result in results:
        variables.update(result)

    code = await generate_and_format_code(variables=variables)
    OUTPUT_FILE.write_bytes(code)


if __name__ == "__main__":
    asyncio.run(main())
