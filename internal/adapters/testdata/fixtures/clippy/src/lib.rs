// A crate that denies warnings fails its build over any lint, here the unused
// variable in loud(). The adapter has to get an answer out of it anyway.
#![deny(warnings)]

pub fn stub() -> u32 {
    todo!() // want: artifact/todo-stub
}

pub fn loud(value: Option<u32>) -> u32 {
    let unused = 1;
    println!("got {:?}", value); // want: code/debug-logging
    value.unwrap() // want: code/panic-as-control-flow
}

#[allow(clippy::too_many_arguments)]
pub fn wide(a: u8, b: u8, c: u8, d: u8, e: u8, f: u8, g: u8) -> u8 { // want: structure/too-many-params
    a + b + c + d + e + f + g
}

pub fn narrow(a: u8, b: u8, c: u8, d: u8, e: u8, f: u8) -> u8 {
    a + b + c + d + e + f
}

pub fn flag(ready: bool) -> bool {
    if ready { true } else { false } // want: structure/if-else-returns-boolean
}

pub fn explicit(ready: bool) -> bool {
    return ready; // want: structure/not-simplest-form
}

#[cfg(test)]
mod tests {
    #[test]
    fn unwrap_in_a_test_is_an_assertion() {
        let value: Option<u32> = Some(1);
        assert_eq!(value.unwrap(), 1);
    }
}
