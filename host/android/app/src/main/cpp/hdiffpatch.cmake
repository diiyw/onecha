include(FetchContent)
FetchContent_Declare(hdiffpatch
    URL https://codeload.github.com/sisong/HDiffPatch/tar.gz/4c752d8a96452e754d59e34ca8952405e4f0cc7e
    URL_HASH SHA256=61ef672828b2e15cbb417518085f2c03ba2be3691922dc74c714831d7b9e1825
    TLS_VERIFY ON
)
FetchContent_GetProperties(hdiffpatch)
if(NOT hdiffpatch_POPULATED)
    FetchContent_Populate(hdiffpatch)
endif()
