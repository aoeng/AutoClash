package dev.autoclash.autoclash

internal interface MobileEngine {
    fun start(fd: Int, home: String, command: String, protect: (Int) -> Boolean): String
    fun command(command: String): String
    fun status(): String
    fun stop()
}
