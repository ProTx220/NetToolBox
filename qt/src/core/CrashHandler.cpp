#include "CrashHandler.h"

#include <QtGlobal>

#ifdef Q_OS_WIN
#include <windows.h>
#include <dbghelp.h>

#include <cstdio>

namespace {
LONG WINAPI onCrash(EXCEPTION_POINTERS *ep)
{
    HANDLE proc = GetCurrentProcess();
    HANDLE thread = GetCurrentThread();
    SymSetOptions(SYMOPT_LOAD_LINES | SYMOPT_UNDNAME | SYMOPT_DEFERRED_LOADS);
    SymInitialize(proc, nullptr, TRUE);

    CONTEXT ctx = *ep->ContextRecord;
    STACKFRAME64 frame{};
    frame.AddrPC.Offset = ctx.Rip;
    frame.AddrPC.Mode = AddrModeFlat;
    frame.AddrFrame.Offset = ctx.Rbp;
    frame.AddrFrame.Mode = AddrModeFlat;
    frame.AddrStack.Offset = ctx.Rsp;
    frame.AddrStack.Mode = AddrModeFlat;

    // Also keep a copy in %TEMP%\teltobox-crash.txt (GUI builds have no console).
    char tmp[MAX_PATH] = {};
    GetTempPathA(MAX_PATH, tmp);
    char path[MAX_PATH + 32] = {};
    std::snprintf(path, sizeof(path), "%steltobox-crash.txt", tmp);
    FILE *file = std::fopen(path, "w");
    auto out = [file](const char *fmt, auto... args) {
        std::fprintf(stderr, fmt, args...);
        if (file)
            std::fprintf(file, fmt, args...);
    };

    out("\n*** TeltoBox crashed: exception 0x%08lx\n", ep->ExceptionRecord->ExceptionCode);
    for (int i = 0; i < 48; ++i) {
        if (!StackWalk64(IMAGE_FILE_MACHINE_AMD64, proc, thread, &frame, &ctx, nullptr,
                         SymFunctionTableAccess64, SymGetModuleBase64, nullptr)
            || frame.AddrPC.Offset == 0)
            break;
        alignas(SYMBOL_INFO) char buf[sizeof(SYMBOL_INFO) + 512];
        auto *sym = reinterpret_cast<SYMBOL_INFO *>(buf);
        sym->SizeOfStruct = sizeof(SYMBOL_INFO);
        sym->MaxNameLen = 511;
        DWORD64 disp = 0;
        const char *name = SymFromAddr(proc, frame.AddrPC.Offset, &disp, sym) ? sym->Name : "?";
        IMAGEHLP_LINE64 line{};
        line.SizeOfStruct = sizeof(line);
        DWORD lineDisp = 0;
        if (SymGetLineFromAddr64(proc, frame.AddrPC.Offset, &lineDisp, &line))
            out("  #%02d %s  (%s:%lu)\n", i, name, line.FileName, line.LineNumber);
        else
            out("  #%02d %s\n", i, name);
    }
    std::fflush(stderr);
    if (file)
        std::fclose(file);
    return EXCEPTION_EXECUTE_HANDLER;
}
} // namespace

void CrashHandler::install()
{
    SetUnhandledExceptionFilter(onCrash);
}
#else
void CrashHandler::install() {}
#endif
