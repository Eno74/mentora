// No console window next to the app's window in a release build.
#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

fn main() {
    mentora_lib::run()
}
