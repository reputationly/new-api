#!/usr/bin/env python3
"""从 holiday-cn 拉取中国法定节假日年度 JSON，更新 setting/ratio_setting/cn_holidays/。

用法：
    python3 scripts/update_cn_holidays.py            # 更新今年 + 明年
    python3 scripts/update_cn_holidays.py 2028 2029  # 更新指定年份
"""
import argparse
import datetime
import json
import pathlib
import sys
import urllib.request

MIRRORS = [
    "https://fastly.jsdelivr.net/gh/NateScarlet/holiday-cn@master/{year}.json",
    "https://cdn.jsdelivr.net/gh/NateScarlet/holiday-cn@master/{year}.json",
    "https://raw.githubusercontent.com/NateScarlet/holiday-cn/master/{year}.json",
]


def fetch(year):
    errors = []
    for template in MIRRORS:
        url = template.format(year=year)
        try:
            request = urllib.request.Request(
                url, headers={"User-Agent": "new-api-cn-holiday-updater"}
            )
            with urllib.request.urlopen(request, timeout=20) as response:
                data = json.load(response)
            if data.get("year") != year:
                raise ValueError(f"year mismatch: {data.get('year')}")
            days = data.get("days")
            if not isinstance(days, list) or not days:
                raise ValueError("missing days")
            off_days = [d["date"] for d in days if d.get("isOffDay")]
            if not off_days:
                raise ValueError("no isOffDay dates")
            return data
        except Exception as exc:  # noqa: BLE001 - 换下一个镜像
            errors.append(f"{url}: {exc}")
    raise RuntimeError("; ".join(errors))


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("years", nargs="*", type=int)
    parser.add_argument(
        "--out",
        type=pathlib.Path,
        default=pathlib.Path(__file__).resolve().parent.parent
        / "setting/ratio_setting/cn_holidays",
    )
    args = parser.parse_args()
    this_year = datetime.date.today().year
    years = args.years or [this_year, this_year + 1]
    args.out.mkdir(parents=True, exist_ok=True)

    for year in years:
        data = fetch(year)
        path = args.out / f"{year}.json"
        path.write_text(
            json.dumps(data, ensure_ascii=False, indent=4) + "\n", encoding="utf-8"
        )
        off_days = [d["date"] for d in data["days"] if d.get("isOffDay")]
        print(f"{year}: {len(off_days)} 个放假日期 -> {path}")
        for paper in data.get("papers", []):
            print(f"  国务院原文: {paper}")


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:  # noqa: BLE001
        print(f"更新失败: {exc}", file=sys.stderr)
        sys.exit(1)
