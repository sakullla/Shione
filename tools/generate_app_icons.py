"""Build Shione's wave emblem and runtime assets offline. Requires Pillow."""
from pathlib import Path
from PIL import Image, ImageDraw

ROOT = Path(__file__).resolve().parents[1]
WEB = ROOT / "internal/web/assets"
REPORT = ROOT / "internal/report/assets"
MASTER = ROOT / "docs/design/shione-avatar.png"
SIZE = 1024

def ribbon(draw, start, curves, color):
    points = [start]
    for first, second, end in curves:
        x, y = points[-1]
        for i in range(1, 49):
            t = i / 48
            u = 1 - t
            points.append((
                u**3*x + 3*u*u*t*first[0] + 3*u*t*t*second[0] + t**3*end[0],
                u**3*y + 3*u*u*t*first[1] + 3*u*t*t*second[1] + t**3*end[1],
            ))
    draw.polygon(points, fill=color)

def wave_icon():
    image = Image.new("RGB", (SIZE, SIZE), "#102F3A")
    draw = ImageDraw.Draw(image)
    # A breaking crest and its offset echo share the upward sweep of a tide gauge.
    ribbon(draw, (110, 612), [
        ((318, 620), (350, 225), (657, 249)),
        ((749, 257), (803, 311), (812, 373)),
        ((708, 316), (651, 373), (620, 434)),
        ((541, 609), (358, 741), (110, 612)),
    ], "#72E6CA")
    ribbon(draw, (210, 710), [
        ((330, 743), (447, 704), (560, 594)),
        ((713, 440), (787, 460), (916, 544)),
        ((765, 518), (726, 601), (622, 683)),
        ((500, 782), (354, 819), (210, 710)),
    ], "#F6CE85")
    # The pale fold and blush underside give the ribbon its cel-shaded profile.
    ribbon(draw, (274, 582), [
        ((423, 474), (449, 260), (649, 265)),
        ((469, 303), (463, 482), (274, 582)),
    ], "#D3F9EE")
    ribbon(draw, (403, 750), [
        ((589, 715), (680, 483), (841, 519)),
        ((705, 524), (643, 695), (478, 750)),
        ((443, 759), (419, 757), (403, 750)),
    ], "#EBAAA9")
    return image


def mascot():
    """Original sea-fox mask. All curves share one 256-unit drawing grid."""
    image = Image.new("RGBA", (SIZE, SIZE))
    draw = ImageDraw.Draw(image)
    ink, fur, foam, shade = "#173C49", "#FFF5DB", "#9AE9D8", "#50AEAD"

    def shape(color, start, *segments):
        def scale(p):
            return (4 * p[0], 4 * p[1])
        ribbon(draw, scale(start), [
            tuple(scale(segment[i:i+2]) for i in range(0,6,2))
            for segment in segments
        ], color)

    # Ears and cheek tufts form a single silhouette at avatar size.
    shape(ink, (40,117), (33,91,35,53,46,31), (69,40,84,55,96,69),
          (116,61,143,59,161,65), (178,48,198,36,211,33),
          (219,60,216,94,213,111), (221,131,216,148,226,154),
          (220,159,212,162,206,163), (208,168,214,173,218,175),
          (202,179,194,184,182,189), (167,207,146,219,128,225),
          (105,218,84,199,71,191), (60,188,48,181,35,179),
          (41,175,45,171,49,167), (39,165,32,162,26,157),
          (38,151,41,139,40,117))
    shape(fur, (48,117), (41,88,42,57,49,41), (70,53,85,66,94,77),
          (117,69,143,67,163,73), (179,55,193,47,207,42),
          (213,66,209,96,205,115), (214,135,208,149,217,155),
          (213,158,206,159,198,161), (201,166,203,171,207,174),
          (195,177,187,182,177,184), (162,202,143,212,128,217),
          (111,212,88,193,77,185), (67,183,58,178,47,176),
          (52,172,56,168,59,163), (49,162,41,159,37,157),
          (45,149,49,135,48,117))
    shape("#F4B5A7",(49,53),(58,59,73,72,80,83),(66,84,59,93,53,103),(48,88,47,68,49,53))
    shape("#F4B5A7",(202,53),(204,69,202,90,198,101),(191,87,181,83,174,81),(182,71,192,59,202,53))
    # Asymmetric cel-shaded fringe, curling over the left eye.
    shape(shade,(43,127),(45,87,73,75,98,70),(113,69,124,59,128,48),
          (134,55,136,62,133,67),(157,52,181,57,193,66),
          (180,66,177,71,174,75),(189,80,203,92,206,106),
          (181,87,154,87,137,98),(131,111,117,125,92,128),
          (101,119,106,111,108,104),(92,119,76,128,57,129),
          (60,146,58,152,51,159),(46,148,43,137,43,127))
    shape(foam,(43,119),(49,85,75,77,99,71),(116,68,123,57,128,48),
          (132,57,130,68,125,73),(145,63,170,56,188,66),
          (176,66,164,74,161,78),(178,78,191,87,196,94),
          (173,84,151,86,137,96),(120,111,110,116,101,118),
          (110,109,115,101,116,96),(94,111,81,120,57,123),
          (56,134,54,142,52,146),(47,137,44,128,43,119))
    shape("#DEFFF0",(60,104),(74,82,100,84,116,73),(108,87,84,89,60,104))
    # Narrow eye silhouettes, amber irises, and a small shared catchlight.
    for mirror in (False,True):
        def eye_shape(color,start,*segments):
            if mirror:
                start=(256-start[0],start[1])
                segments=[tuple(256-v if i%2==0 else v for i,v in enumerate(seg)) for seg in segments]
            shape(color,start,*segments)
        eye_shape(ink,(63,132),(80,133,98,133,111,145),(108,159,100,165,89,162),
                  (79,158,75,149,71,143),(68,141,65,136,63,132))
        eye_shape("#F1B96D",(80,141),(87,141,98,143,104,147),(102,157,95,161,90,157),
                  (84,154,82,147,80,141))
        eye_shape("#FFF9E1",(82,141),(85,139,89,141,89,144),(88,148,84,146,82,141))
        eye_shape("#DE978E",(62,154),(69,156,73,158,78,163),(74,163,67,161,62,154))
    shape(ink,(121,173),(125,170,132,170,136,173),(134,178,131,179,128,180),
          (125,178,123,176,121,173))
    shape("#EBB7A2",(114,188),(121,191,125,188,128,186),(132,189,137,191,143,187),
          (140,197,134,198,128,193),(123,198,118,195,114,188))
    # A four-point tide-star hairpin.
    shape("#D29368",(168,82),(171,95,172,97,182,100),(172,102,171,108,168,118),
          (166,106,162,103,155,100),(164,97,166,91,168,82))
    shape("#FFE4A6",(167,81),(170,92,172,96,180,98),(172,101,170,104,167,114),
          (165,104,161,100,154,98),(162,95,165,91,167,81))
    return image


def main():
    wave = wave_icon()
    portrait = mascot()
    image = Image.new("RGB", portrait.size, "#102F3A")
    image.paste(portrait, mask=portrait.getchannel("A"))
    portrait.resize((384,384),Image.Resampling.LANCZOS).save(WEB/"shione.png", optimize=True)
    MASTER.parent.mkdir(parents=True, exist_ok=True)
    image.save(MASTER, optimize=True)
    for size, path in [(180, WEB/"touch-icon.png"), (64, WEB/"mark.png")]:
        image.resize((size, size), Image.Resampling.LANCZOS).save(path, optimize=True)
    for size, path in [(44, REPORT/"mark.png"), (104, REPORT/"portrait.png")]:
        portrait.resize((size, size), Image.Resampling.LANCZOS).save(path, optimize=True)
    wave.save(WEB/"favicon.ico", sizes=[(16,16), (32,32), (48,48)])

if __name__ == "__main__":
    main()
