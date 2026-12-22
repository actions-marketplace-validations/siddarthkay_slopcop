def pointless_rethrow(value):
    try:
        return parse(value)
    except ValueError:  # want: code/pointless-rethrow
        raise


def wrap_and_rethrow(value):
    try:
        return parse(value)
    except ValueError as err:
        raise LookupError(value) from err


def debug_print(value):
    print(value)  # want: code/debug-logging


class Shape:
    @classmethod
    def build(cls, unused):  # want: structure/dead-parameter
        return cls()


def six_parameters(a, b, c, d, e, f):
    return a + b + c + d + e + f


def seven_parameters(a, b, c, d, e, f, g):  # want: structure/too-many-params
    return a + b + c + d + e + f + g


def ternary_boolean(ready):
    return True if ready else False  # want: structure/redundant-boolean


def contradiction(ready):
    return ready and not ready  # want: structure/duplicate-condition


def explicit_none(value):
    if value:
        record(value)
    return None  # want: structure/not-simplest-form


def reraise_by_name(value):
    try:
        return parse(value)
    except ValueError as err:
        record(value)
        raise err  # want: structure/not-simplest-form


def blanket_noqa(value):
    print(value)  # noqa # want: artifact/blanket-suppression


def stale_noqa(value):
    return value  # noqa: T201 # want: artifact/unused-suppression


def noqa_in_use(value):
    print(value)  # noqa: T201


# E501 is a rule ruff was not asked about here, and C901 turns on a limit the
# repository may set lower. Neither directive can be called unused.
def noqa_for_the_repository(value):
    record(value)  # noqa: E501
    return value  # noqa: C901


# Twelve paths: over ruff's own default of ten, inside the twenty SlopCop asks
# of every language.
def within_the_limit(n):
    total = 0
    if n > 1:
        total += 1
    if n > 2:
        total += 2
    if n > 3:
        total += 3
    if n > 4:
        total += 4
    if n > 5:
        total += 5
    if n > 6:
        total += 6
    if n > 7:
        total += 7
    if n > 8:
        total += 8
    if n > 9:
        total += 9
    if n > 10:
        total += 10
    if n > 11:
        total += 11
    return total


def over_the_limit(n):  # want: shape/complex-function
    total = 0
    if n > 1:
        total += 1
    if n > 2:
        total += 2
    if n > 3:
        total += 3
    if n > 4:
        total += 4
    if n > 5:
        total += 5
    if n > 6:
        total += 6
    if n > 7:
        total += 7
    if n > 8:
        total += 8
    if n > 9:
        total += 9
    if n > 10:
        total += 10
    if n > 11:
        total += 11
    if n > 12:
        total += 12
    if n > 13:
        total += 13
    if n > 14:
        total += 14
    if n > 15:
        total += 15
    if n > 16:
        total += 16
    if n > 17:
        total += 17
    if n > 18:
        total += 18
    if n > 19:
        total += 19
    if n > 20:
        total += 20
    if n > 21:
        total += 21
    return total
