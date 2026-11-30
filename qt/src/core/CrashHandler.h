#pragma once

// Prints a symbolised stack trace to stderr when the process crashes (Windows, needs the PDB).
namespace CrashHandler {
void install();
}
