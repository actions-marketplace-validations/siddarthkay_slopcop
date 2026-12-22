/* eslint-disable */ // want: artifact/blanket-suppression

// Nothing below is reported, which is what the directive above is reported for.
export function hidden(value) {
  console.log(value);
}
