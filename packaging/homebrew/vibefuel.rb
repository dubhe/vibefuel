# Homebrew Cask Formula (publish into a `github.com/dubhe/homebrew-tap` repo under `Casks/vibefuel.rb`)
# Users install with:
#   brew tap dubhe/tap
#   brew install --cask vibefuel
cask "vibefuel" do
  version "0.1.0"
  sha256 :no_check # Replace with exact contents of VibeFuel-v0.1.0.dmg.sha256 on release

  url "https://github.com/dubhe/vibefuel/releases/download/v#{version}/VibeFuel-v#{version}.dmg"
  name "VibeFuel"
  desc "Native macOS menu bar fuel gauge, cache-drain ledger, and unified session vault for AI coding subscriptions"
  homepage "https://vibefuel.pages.dev/"

  depends_on macos: ">= :monterey"

  app "VibeFuel.app"
  binary "#{appdir}/VibeFuel.app/Contents/MacOS/vibefuel"

  zap trash: [
    "~/.cache/vibefuel",
    "~/.config/vibefuel",
  ]
end
