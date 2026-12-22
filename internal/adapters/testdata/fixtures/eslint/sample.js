export function debugPrint(value) {
  console.log(value); // want: code/debug-logging
}

export function staleDirective(value) {
  // eslint-disable-next-line no-console -- want: artifact/unused-suppression
  return value;
}

// A repository may hold a function to a lower limit than SlopCop does, so a
// directive for a limit is never called unused.
export function directiveForALimit(value) {
  // eslint-disable-next-line complexity -- our limit is 8
  return value;
}

export function directiveInUse(value) {
  // eslint-disable-next-line no-console -- the command prints its result
  console.log(value);
}

export function blanketDirective(value) {
  /* want: artifact/blanket-suppression */ // eslint-disable-next-line
  console.log(value);
}

export function emptyCatch() {
  try {
    work();
  } catch (error) {} // want: code/empty-catch
}

export function explainedCatch() {
  try {
    load();
  } catch (error) {
    // the file is optional, and missing means the defaults
  }
}

export function emptyBlock(ready) {
  if (ready) {} // want: structure/not-simplest-form
}

export function emptyFunction() {} // want: structure/empty-function

export function sixParameters(a, b, c, d, e, f) {
  return a + b + c + d + e + f;
}

export function sevenParameters(a, b, c, d, e, f, g) { // want: structure/too-many-params
  return a + b + c + d + e + f + g;
}
