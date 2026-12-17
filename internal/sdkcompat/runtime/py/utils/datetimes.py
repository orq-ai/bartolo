from datetime import datetime, timedelta

from pydantic import TypeAdapter


def parse_datetime(datetime_string: str) -> datetime:
    return TypeAdapter(datetime).validate_python(datetime_string)


def parse_duration(duration_string: str) -> timedelta:
    return TypeAdapter(timedelta).validate_python(duration_string)


def format_duration(duration: timedelta) -> str:
    return TypeAdapter(timedelta).dump_python(duration, mode="json")
