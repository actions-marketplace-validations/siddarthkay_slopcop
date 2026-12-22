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
