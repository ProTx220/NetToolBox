cmake_minimum_required(VERSION 3.21)
project(TeltoBox VERSION 0.22.0 LANGUAGES CXX)

set(CMAKE_CXX_STANDARD 20)
set(CMAKE_CXX_STANDARD_REQUIRED ON)

find_package(Qt6 6.5 REQUIRED COMPONENTS Core Gui Widgets Network Svg Concurrent)
find_package(Qt6 6.5 QUIET COMPONENTS HttpServer)

# Static Qt built with the static MSVC runtime (tools/build-static-qt.ps1, ./build.ps1 -Static):
# everything must use /MT too, the result is one self-contained teltobox.exe.
if(MSVC AND QT_FEATURE_static_runtime)
    set(CMAKE_MSVC_RUNTIME_LIBRARY "MultiThreaded$<$<CONFIG:Debug>:Debug>")
endif()

qt_standard_project_setup()

qt_add_executable(teltobox WIN32
    src/main.cpp
    src/api/RutosClient.h        src/api/RutosClient.cpp
    src/api/Endpoints.h
    src/api/ApiSpec.h            src/api/ApiSpec.cpp
    src/api/SpecProvider.h       src/api/SpecProvider.cpp
    src/api/Backup.h             src/api/Backup.cpp
    src/api/Fleet.h              src/api/Fleet.cpp
    src/api/FleetAlerts.h        src/api/FleetAlerts.cpp
    src/api/ConfigSnapshot.h     src/api/ConfigSnapshot.cpp
    src/core/JsonUtil.h          src/core/JsonUtil.cpp
    src/core/Format.h            src/core/Format.cpp
    src/core/CrashHandler.h      src/core/CrashHandler.cpp
    src/core/SecretBox.h         src/core/SecretBox.cpp
    src/core/DeviceStore.h       src/core/DeviceStore.cpp
    src/net/NeighborScanner.h    src/net/NeighborScanner.cpp
    src/net/ReachabilityProbe.h  src/net/ReachabilityProbe.cpp
    src/ui/Theme.h               src/ui/Theme.cpp
    src/ui/Icons.h               src/ui/Icons.cpp
    src/ui/Widgets.h             src/ui/Widgets.cpp
    src/ui/DashboardView.h       src/ui/DashboardView.cpp
    src/ui/FloatingFrame.h       src/ui/FloatingFrame.cpp
    src/ui/InterfacesView.h      src/ui/InterfacesView.cpp
    src/ui/SpecForm.h            src/ui/SpecForm.cpp
    src/ui/ConfigPage.h          src/ui/ConfigPage.cpp
    src/ui/SettingsBrowser.h     src/ui/SettingsBrowser.cpp
    src/ui/PackagesView.h        src/ui/PackagesView.cpp
    src/ui/LauncherWindow.h      src/ui/LauncherWindow.cpp
    src/ui/DeviceWindow.h        src/ui/DeviceWindow.cpp
    src/ui/JsonTableView.h       src/ui/JsonTableView.cpp
    src/ui/MobileView.h          src/ui/MobileView.cpp
    src/ui/SignalGraph.h         src/ui/SignalGraph.cpp
    src/ui/ApiExplorer.h         src/ui/ApiExplorer.cpp
    src/ui/TableTools.h          src/ui/TableTools.cpp
    src/ui/ToolsView.h           src/ui/ToolsView.cpp
    src/ui/LogView.h             src/ui/LogView.cpp
    src/ui/MessagesView.h        src/ui/MessagesView.cpp
    src/ui/UsageView.h           src/ui/UsageView.cpp
    src/ui/Tray.h                src/ui/Tray.cpp
    src/ui/MaintenanceView.h     src/ui/MaintenanceView.cpp
    src/ui/BatchBackupDialog.h   src/ui/BatchBackupDialog.cpp
    src/ui/FleetView.h           src/ui/FleetView.cpp
    src/ui/SpeedTestView.h       src/ui/SpeedTestView.cpp
    src/ui/StarlinkView.h        src/ui/StarlinkView.cpp
    src/ui/ClientsView.h         src/ui/ClientsView.cpp
    src/ui/SshView.h             src/ui/SshView.cpp
    src/ui/SnapshotsView.h       src/ui/SnapshotsView.cpp
    src/ui/BulkJob.h             src/ui/BulkJob.cpp
    src/ui/BulkDialog.h          src/ui/BulkDialog.cpp
    src/ui/FleetScheduler.h      src/ui/FleetScheduler.cpp
    src/term/TerminalEmulator.h  src/term/TerminalEmulator.cpp
    src/term/TerminalWidget.h    src/term/TerminalWidget.cpp
    src/term/PtyProcess.h        src/term/PtyProcess.cpp
)
target_include_directories(teltobox PRIVATE src)
target_compile_definitions(teltobox PRIVATE TELTOBOX_VERSION="${PROJECT_VERSION}")
if(WIN32)
    # Icon + version info in the exe itself (what Explorer shows; the single static exe has nothing else).
    set(TELTOBOX_ICO "${CMAKE_CURRENT_SOURCE_DIR}/packaging/windows/teltobox.ico")
    configure_file(packaging/windows/teltobox.rc.in "${CMAKE_CURRENT_BINARY_DIR}/teltobox.rc" @ONLY)
    target_sources(teltobox PRIVATE "${CMAKE_CURRENT_BINARY_DIR}/teltobox.rc")
endif()
target_link_libraries(teltobox PRIVATE Qt6::Widgets Qt6::Network Qt6::Svg Qt6::Concurrent)
# Linux install + packages: ./build.sh --package (RPM for Fedora, plus .tar.gz).
if(UNIX AND NOT APPLE)
    include(GNUInstallDirs)
    install(TARGETS teltobox RUNTIME DESTINATION ${CMAKE_INSTALL_BINDIR})
    install(FILES packaging/linux/teltobox.desktop DESTINATION ${CMAKE_INSTALL_DATADIR}/applications)
    install(FILES packaging/linux/teltobox.svg DESTINATION ${CMAKE_INSTALL_DATADIR}/icons/hicolor/scalable/apps)
    install(FILES packaging/linux/teltobox.png DESTINATION ${CMAKE_INSTALL_DATADIR}/icons/hicolor/256x256/apps)
    install(FILES packaging/linux/teltobox.appdata.xml DESTINATION ${CMAKE_INSTALL_DATADIR}/metainfo)
    install(FILES README.md DESTINATION ${CMAKE_INSTALL_DOCDIR})

    set(CPACK_PACKAGE_NAME teltobox)
    set(CPACK_PACKAGE_VERSION ${PROJECT_VERSION})
    set(CPACK_PACKAGE_VENDOR "TeltoBox")
    set(CPACK_PACKAGE_DESCRIPTION_SUMMARY "WinBox-style manager for Teltonika RutOS routers")
    set(CPACK_PACKAGE_DESCRIPTION "Desktop client for Teltonika RutOS routers: overview, settings generated from the router's API, SMS, data usage, logs, tools, backups, firmware, fleet view and an SSH terminal.")
    set(CPACK_PACKAGING_INSTALL_PREFIX /usr)
    set(CPACK_PACKAGE_FILE_NAME "teltobox-${PROJECT_VERSION}-${CMAKE_SYSTEM_PROCESSOR}")
    set(CPACK_RPM_PACKAGE_LICENSE "MIT")
    set(CPACK_RPM_PACKAGE_GROUP "Applications/Internet")
    set(CPACK_RPM_PACKAGE_URL "https://developers.teltonika-networks.com/")
    # Qt / libsecret come from rpmbuild's automatic library dependencies; ssh is run, not linked.
    set(CPACK_RPM_PACKAGE_REQUIRES "openssh-clients")
    set(CPACK_RPM_PACKAGE_AUTOREQ ON)
    set(CPACK_RPM_EXCLUDE_FROM_AUTO_FILELIST_ADDITION
        /usr/share/applications /usr/share/icons /usr/share/icons/hicolor /usr/share/icons/hicolor/scalable
        /usr/share/icons/hicolor/scalable/apps /usr/share/icons/hicolor/256x256
        /usr/share/icons/hicolor/256x256/apps /usr/share/metainfo /usr/share/doc)
    set(CPACK_RPM_FILE_NAME RPM-DEFAULT)
    include(CPack)
endif()

if(UNIX AND NOT APPLE)
    # forkpty() for the SSH terminal (in libutil before glibc 2.34)
    target_link_libraries(teltobox PRIVATE util)
    # Saved passwords in the desktop keyring (Secret Service: GNOME Keyring, KWallet). Optional.
    find_package(PkgConfig QUIET)
    if(PkgConfig_FOUND)
        pkg_check_modules(LIBSECRET IMPORTED_TARGET libsecret-1)
    endif()
    if(LIBSECRET_FOUND)
        message(STATUS "Saved passwords: Secret Service (libsecret ${LIBSECRET_VERSION})")
        target_link_libraries(teltobox PRIVATE PkgConfig::LIBSECRET)
        target_compile_definitions(teltobox PRIVATE TELTOBOX_HAVE_LIBSECRET)
    else()
        message(WARNING "libsecret-1 not found: saved router passwords will only be base64-encoded")
    endif()
endif()
if(WIN32)
    target_link_libraries(teltobox PRIVATE crypt32 dbghelp)
endif()

# UI tests (offscreen): mouse gestures of the floating window frame.
find_package(Qt6 6.5 QUIET COMPONENTS Test)
if(TARGET Qt6::Test)
    enable_testing()
    qt_add_executable(teltobox-tests
        tests/tst_floatingframe.cpp
        src/ui/FloatingFrame.cpp src/ui/Theme.cpp src/ui/Icons.cpp
    )
    set_target_properties(teltobox-tests PROPERTIES WIN32_EXECUTABLE OFF)
    target_include_directories(teltobox-tests PRIVATE src)
    target_link_libraries(teltobox-tests PRIVATE Qt6::Widgets Qt6::Svg Qt6::Test)
    add_test(NAME floatingframe COMMAND teltobox-tests)
    set_tests_properties(floatingframe PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen")

    # Spec parser test (downloads the spec once into the app cache).
    qt_add_executable(teltobox-spec-tests
        tests/tst_apispec.cpp
        src/api/ApiSpec.cpp src/api/SpecProvider.cpp
    )
    set_target_properties(teltobox-spec-tests PROPERTIES WIN32_EXECUTABLE OFF)
    target_include_directories(teltobox-spec-tests PRIVATE src)
    target_link_libraries(teltobox-spec-tests PRIVATE Qt6::Core Qt6::Network Qt6::Concurrent Qt6::Test)
    add_test(NAME apispec COMMAND teltobox-spec-tests)

    # Generated settings UI (form logic + end-to-end edit against rutos-mock).
    qt_add_executable(teltobox-settings-tests
        tests/tst_settings.cpp
        src/api/ApiSpec.cpp src/api/SpecProvider.cpp src/api/RutosClient.cpp
        src/core/JsonUtil.cpp src/core/Format.cpp
        src/ui/SpecForm.cpp src/ui/ConfigPage.cpp src/ui/JsonTableView.cpp src/ui/Widgets.cpp
        src/ui/SettingsBrowser.cpp
        src/ui/TableTools.cpp src/ui/ToolsView.cpp src/ui/LogView.cpp src/ui/SignalGraph.cpp
        src/ui/MessagesView.cpp src/ui/UsageView.cpp
        src/api/Backup.cpp src/ui/MaintenanceView.cpp src/ui/BatchBackupDialog.cpp
        src/core/DeviceStore.cpp src/core/SecretBox.cpp
        src/api/Fleet.cpp src/api/FleetAlerts.cpp src/ui/FleetView.cpp src/ui/BulkJob.cpp src/ui/BulkDialog.cpp src/ui/FleetScheduler.cpp src/ui/SpeedTestView.cpp src/ui/StarlinkView.cpp src/ui/ClientsView.cpp
        src/ui/SshView.cpp src/term/TerminalEmulator.cpp src/term/TerminalWidget.cpp src/term/PtyProcess.cpp
        src/api/ConfigSnapshot.cpp src/ui/SnapshotsView.cpp
        src/ui/Theme.cpp src/ui/Icons.cpp
    )
    set_target_properties(teltobox-settings-tests PROPERTIES WIN32_EXECUTABLE OFF)
    target_include_directories(teltobox-settings-tests PRIVATE src)
    target_link_libraries(teltobox-settings-tests PRIVATE Qt6::Widgets Qt6::Network Qt6::Svg Qt6::Concurrent Qt6::Test)
    if(UNIX AND NOT APPLE)
        target_link_libraries(teltobox-settings-tests PRIVATE util)
        if(LIBSECRET_FOUND)
            target_link_libraries(teltobox-settings-tests PRIVATE PkgConfig::LIBSECRET)
            target_compile_definitions(teltobox-settings-tests PRIVATE TELTOBOX_HAVE_LIBSECRET)
        endif()
    endif()
    if(WIN32)
        target_link_libraries(teltobox-settings-tests PRIVATE crypt32)
    endif()
    add_test(NAME settings COMMAND teltobox-settings-tests)
    set_tests_properties(settings PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen")
endif()

# One-window flow: router list and router sessions in the same main window (needs rutos-mock).
if(TARGET Qt6::Test)
    get_target_property(_app_sources teltobox SOURCES)
    list(FILTER _app_sources EXCLUDE REGEX "(main\.cpp|\.rc)$")
    qt_add_executable(teltobox-window-tests tests/tst_window.cpp ${_app_sources})
    set_target_properties(teltobox-window-tests PROPERTIES WIN32_EXECUTABLE OFF)
    target_include_directories(teltobox-window-tests PRIVATE src)
    target_compile_definitions(teltobox-window-tests PRIVATE TELTOBOX_VERSION="${PROJECT_VERSION}")
    target_link_libraries(teltobox-window-tests PRIVATE Qt6::Widgets Qt6::Network Qt6::Svg Qt6::Concurrent Qt6::Test)
    if(WIN32)
        target_link_libraries(teltobox-window-tests PRIVATE crypt32 dbghelp)
    elseif(UNIX AND NOT APPLE)
        target_link_libraries(teltobox-window-tests PRIVATE util)
        if(LIBSECRET_FOUND)
            target_link_libraries(teltobox-window-tests PRIVATE PkgConfig::LIBSECRET)
            target_compile_definitions(teltobox-window-tests PRIVATE TELTOBOX_HAVE_LIBSECRET)
        endif()
    endif()
    add_test(NAME window COMMAND teltobox-window-tests)
    set_tests_properties(window PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen")
endif()

# Fake RutOS API server for development without hardware.
if(TARGET Qt6::HttpServer)
    # Built-in SSH terminal: emulator, keys, pseudo terminal, ssh client.
    qt_add_executable(teltobox-terminal-tests
        tests/tst_terminal.cpp
        src/term/TerminalEmulator.cpp src/term/TerminalWidget.cpp src/term/PtyProcess.cpp
        src/ui/SshView.cpp src/ui/Widgets.cpp src/ui/Theme.cpp src/ui/Icons.cpp
    )
    set_target_properties(teltobox-terminal-tests PROPERTIES WIN32_EXECUTABLE OFF)
    target_include_directories(teltobox-terminal-tests PRIVATE src)
    target_link_libraries(teltobox-terminal-tests PRIVATE Qt6::Widgets Qt6::Svg Qt6::Test)
    if(UNIX AND NOT APPLE)
        target_link_libraries(teltobox-terminal-tests PRIVATE util)
    endif()
    add_test(NAME terminal COMMAND teltobox-terminal-tests)
    set_tests_properties(terminal PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen")

    # Saved passwords: DPAPI / Secret Service / base64 fallback, address book round trip.
    qt_add_executable(teltobox-secrets-tests tests/tst_secrets.cpp src/core/SecretBox.cpp src/core/DeviceStore.cpp)
    target_include_directories(teltobox-secrets-tests PRIVATE src)
    target_link_libraries(teltobox-secrets-tests PRIVATE Qt6::Core Qt6::Test)
    if(WIN32)
        target_link_libraries(teltobox-secrets-tests PRIVATE crypt32)
    elseif(LIBSECRET_FOUND)
        target_link_libraries(teltobox-secrets-tests PRIVATE PkgConfig::LIBSECRET)
        target_compile_definitions(teltobox-secrets-tests PRIVATE TELTOBOX_HAVE_LIBSECRET)
    endif()
    add_test(NAME secrets COMMAND teltobox-secrets-tests)

    # Windows: tests load Qt DLLs via PATH. Put this Qt first, so another app's Qt on PATH
    # (KeePassXC and others ship their own Qt6Core.dll) can't break them with "entry point not found".
    if(WIN32 AND CMAKE_VERSION VERSION_GREATER_EQUAL 3.22)
        get_target_property(_qtcore_dll Qt6::Core IMPORTED_LOCATION_RELEASE)
        if(NOT _qtcore_dll)
            get_target_property(_qtcore_dll Qt6::Core IMPORTED_LOCATION)
        endif()
        if(_qtcore_dll MATCHES "\\.dll$")
            get_filename_component(_qt_bin "${_qtcore_dll}" DIRECTORY)
            set_property(TEST floatingframe apispec settings window terminal secrets APPEND
                         PROPERTY ENVIRONMENT_MODIFICATION "PATH=path_list_prepend:${_qt_bin}")
        endif()
    endif()

    # Read-only check of a real router: endpoints, every menu page, page screenshots.
    qt_add_executable(teltobox-probe
        tools/probe/main.cpp
        src/api/ApiSpec.cpp src/api/SpecProvider.cpp src/api/RutosClient.cpp
        src/core/JsonUtil.cpp src/core/Format.cpp
        src/ui/SpecForm.cpp src/ui/ConfigPage.cpp src/ui/JsonTableView.cpp src/ui/Widgets.cpp
        src/ui/SettingsBrowser.cpp
        src/ui/TableTools.cpp src/ui/ToolsView.cpp src/ui/LogView.cpp src/ui/SignalGraph.cpp
        src/ui/MessagesView.cpp src/ui/UsageView.cpp
        src/api/Backup.cpp src/ui/MaintenanceView.cpp src/ui/BatchBackupDialog.cpp
        src/core/DeviceStore.cpp src/core/SecretBox.cpp
        src/api/Fleet.cpp src/api/FleetAlerts.cpp src/ui/FleetView.cpp src/ui/BulkJob.cpp src/ui/BulkDialog.cpp src/ui/FleetScheduler.cpp src/ui/SpeedTestView.cpp src/ui/StarlinkView.cpp src/ui/ClientsView.cpp
        src/ui/SshView.cpp src/term/TerminalEmulator.cpp src/term/TerminalWidget.cpp src/term/PtyProcess.cpp
        src/api/ConfigSnapshot.cpp src/ui/SnapshotsView.cpp
        src/ui/Theme.cpp src/ui/Icons.cpp
        src/ui/DashboardView.cpp src/ui/InterfacesView.cpp src/ui/MobileView.cpp src/ui/PackagesView.cpp
    )
    set_target_properties(teltobox-probe PROPERTIES WIN32_EXECUTABLE OFF)
    target_include_directories(teltobox-probe PRIVATE src)
    target_link_libraries(teltobox-probe PRIVATE Qt6::Widgets Qt6::Network Qt6::Svg Qt6::Concurrent)
    if(WIN32)
        target_link_libraries(teltobox-probe PRIVATE crypt32)
    elseif(UNIX AND NOT APPLE)
        target_link_libraries(teltobox-probe PRIVATE util)
        if(LIBSECRET_FOUND)
            target_link_libraries(teltobox-probe PRIVATE PkgConfig::LIBSECRET)
            target_compile_definitions(teltobox-probe PRIVATE TELTOBOX_HAVE_LIBSECRET)
        endif()
    endif()

    qt_add_executable(rutos-mock mock/main.cpp mock/SpecMock.h mock/SpecMock.cpp src/api/ApiSpec.cpp)
    set_target_properties(rutos-mock PROPERTIES WIN32_EXECUTABLE OFF)
    target_include_directories(rutos-mock PRIVATE src)
    target_link_libraries(rutos-mock PRIVATE Qt6::Core Qt6::Network Qt6::HttpServer)
else()
    message(STATUS "Qt6::HttpServer not found: rutos-mock will not be built")
endif()
