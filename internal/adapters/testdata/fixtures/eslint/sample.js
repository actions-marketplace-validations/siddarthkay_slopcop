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
