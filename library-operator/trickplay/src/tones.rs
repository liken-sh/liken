//! The colors of the tiles of an HDR video.
//!
//! An HDR video has its picture on a curve that covers far more brightness than a JPEG does, so
//! a tile with the values as they are looks gray. The filters here run on the frame that is
//! already as small as a tile, so they cost little beside the decode, and they run on the CPU,
//! because a worker without a GPU makes tiles too. Plan 113 compares them with other filters and
//! with the player's own picture.

use volume::ledger::{Stream, StreamColor};

/// The version of the filters, which the attempt of each video with tiles records. The walk
/// opens the gap again for an HDR video with tiles of a lower version. So a change of the
/// filters that a person can see raises the number here and in the walk, and the worker then
/// makes the tiles of every HDR video once more.
pub const VERSION: i64 = 1;

/// The curves that the probe records for an HDR stream: PQ, and HLG.
const PQ: &str = "smpte2084";
const HLG: &str = "arib-std-b67";

/// Linear light is in units of 203 cd/m², the level that BT.2408 gives white paper in an HDR
/// picture, so that white comes near the white of a tile.
const TO_LINEAR: &str = "zscale=t=linear:npl=203,format=gbrpf32le";

/// mobius keeps the shadows and compresses what is brighter. desat=0 keeps the color of a bright
/// object, which the filter would fade to white. The peak is 1000 cd/m² in units of 203. It is
/// stated because many files have none in their metadata, and because the filter reads the
/// metadata in units of 100. A JPEG is full range and its reader converts it with the BT.601
/// matrix, so the tile leaves in both.
const TO_TILE: &str = "zscale=p=bt709,tonemap=mobius:desat=0:peak=4.926,\
                       zscale=t=bt709:m=170m:r=pc,format=yuv420p";

/// The picture of Dolby Vision profile 5 has no BT.2020 colors. Its three planes are Dolby's
/// IPT on the PQ curve, and the metadata of the file gives a curve for each scene that turns the
/// stored planes into it. No filter on the CPU reads that metadata. So these filters take one
/// curve for all scenes, which is near the curves of the files that it was fitted to, and then
/// Dolby's matrices. The brightness is close, and a scene can have a slight tint.
///
/// mergeplanes names the planes I, P, and T as green, blue, and red, because geq computes three
/// planes from each other only in an RGB format. geq then writes L, M, and S, still on the PQ
/// curve, and colorchannelmixer takes them to BT.2020 RGB in linear light. It takes no
/// coefficient above 2, so its coefficients are halved, and npl is half of 203.
const DOLBY_TO_LINEAR: &str = "format=yuv444p16le,mergeplanes=map0p=0:map1p=1:map2p=2:format=gbrp16le,\
geq=r='65535*clip(0.555*pow(g(X,Y)/65535,0.78)\
+0.0975*(1.12*(b(X,Y)/65535-0.5)+0.049)+0.2052*(1.12*(r(X,Y)/65535-0.5)+0.028),0,1)'\
:g='65535*clip(0.555*pow(g(X,Y)/65535,0.78)\
-0.1139*(1.12*(b(X,Y)/65535-0.5)+0.049)+0.1332*(1.12*(r(X,Y)/65535-0.5)+0.028),0,1)'\
:b='65535*clip(0.555*pow(g(X,Y)/65535,0.78)\
+0.0326*(1.12*(b(X,Y)/65535-0.5)+0.049)-0.6769*(1.12*(r(X,Y)/65535-0.5)+0.028),0,1)',\
setparams=colorspace=gbr:color_trc=smpte2084:color_primaries=bt2020:range=pc,\
zscale=t=linear:npl=101.5,format=gbrpf32le,\
colorchannelmixer=rr=1.6194:rg=-1.1628:rb=0.0434:gr=-0.3597:gg=0.9391:gb=-0.0795\
:br=-0.0014:bg=-0.0358:bb=0.5372";

/// The filters that give a small frame of this stream the colors of a tile, and nothing for a
/// stream that needs none.
///
/// A stream without a curve in its record gets none, because nothing says that it is HDR. Dolby
/// Vision with more than 8 bits and no curve is the exception, which is how profile 5 is tagged.
/// Any other Dolby Vision stream has the curve of its base layer.
pub fn filters(stream: &Stream) -> String {
    match stream.color.transfer.as_str() {
        PQ | HLG => format!("{},{TO_LINEAR},{TO_TILE}", tags(&stream.color)),
        "" if stream.dolby_vision && stream.depth > 8 => format!("{DOLBY_TO_LINEAR},{TO_TILE}"),
        _ => String::new(),
    }
}

/// The tags of the frame, all of them, because zscale refuses a frame without a matrix or
/// primaries. What an HDR stream doesn't state, or states in a way that no HDR video uses, is
/// read as BT.2020, which HDR10 and HLG require.
fn tags(color: &StreamColor) -> String {
    let space = match color.space.as_str() {
        known @ ("bt2020nc" | "bt709" | "ictcp") => known,
        _ => "bt2020nc",
    };
    let primaries = match color.primaries.as_str() {
        // ICtCp is defined on BT.2020 alone, and zscale refuses it with other primaries.
        _ if space == "ictcp" => "bt2020",
        known @ ("bt2020" | "bt709" | "smpte431" | "smpte432") => known,
        _ => "bt2020",
    };
    format!(
        "setparams=color_trc={}:color_primaries={primaries}:colorspace={space}",
        color.transfer
    )
}
